import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { CapabilityReport } from '../src/capabilities'
import { I18nProvider } from '../src/i18n/context'
import { BLANK, chosenCard, setupCards, setupDraft, SETUP_GRAPH_TEXT, SETUP_GRAPHS, type SetupStep } from '../src/setup'
import { AGENT_GUIDES, agentState, agentsForGraphs, agentStates, foldAgents, partProblems } from '../src/setupAgents'
import { createOutcome } from '../src/setupCreate'
import { allAvailable, linux, setupMixed, setupNoAgents, setupWindows, gitMissing, shellMissing } from '../src/storybook/capabilityFixtures'
import { SUGGESTED, TEMPLATES, templateDraft } from '../src/templates'
import type { AgentRow, AgentSettings } from '../src/types'
import { Welcome } from '../src/welcome'

const row = (id: string, names: [string, boolean][], extra: Partial<AgentRow> = {}): AgentRow => ({ id, display: id, file: id, source: 'chosen', option: null, model: null, extraNames: [], env: names.map(([name, set]) => ({ name, set })), invalid: false, ...extra })
const settings = (...adapters: AgentRow[]): AgentSettings => ({ catalogue: 'ok', ignored: false, pending: false, adapters })
const tool = (id: string, status: string, reason = '', kind = 'agent_adapter') => ({ id, kind, status, version: status === 'available' ? '1.0.0' : '', reason })
const withTool = (base: CapabilityReport, id: string, status: string): CapabilityReport => ({ ...base, tools: base.tools.map((t) => (t.id === id ? { ...t, status } : t)) })

describe('setup agent rows (F2.11 requirement 10)', () => {
  const state = (t: ReturnType<typeof tool>, config?: AgentRow, os = 'linux') => agentState(t, config, os)
  const unchosen = (id: string) => row(id, [], { file: null, source: 'none' })
  it('gives each report state one row state and at most one action', () => {
    expect(state(tool('codex', 'available'))).toMatchObject({ kind: 'connected', action: null, version: '1.0.0' })
    expect(state(tool('claude', 'detected_no_adapter', '', 'agent_cli'), unchosen('claude'))).toMatchObject({ kind: 'installed', action: 'connect' })
    expect(state(tool('codex', 'not_configured', 'found_on_path'), unchosen('codex'))).toMatchObject({ kind: 'installed', action: 'connect' })
    expect(state(tool('codex', 'not_configured', 'found_on_path'), unchosen('codex'), 'windows')).toMatchObject({ kind: 'installed', action: null })
    expect(state(tool('codex', 'not_configured', 'found_on_path'))).toMatchObject({ kind: 'installed', action: null })
    expect(state(tool('codex', 'not_configured', 'no_binary_configured'))).toMatchObject({ kind: 'missing', action: 'install' })
    expect(state(tool('gemini', 'missing', '', 'agent_cli'))).toMatchObject({ kind: 'missing', action: 'install' })
    expect(state(tool('claude', 'missing', 'not_executable'))).toMatchObject({ kind: 'problem', problem: 'setup.problem.gone', action: 'reconnect' })
    expect(state(tool('codex', 'unsupported_version'))).toMatchObject({ kind: 'problem', action: 'update' })
    expect(state(tool('codex', 'error', 'probe_failed'))).toMatchObject({ kind: 'problem', problem: 'setup.problem.standalone', action: 'check' })
    expect(state(tool('codex', 'error', 'probe_timeout'))).toMatchObject({ kind: 'problem', problem: 'setup.problem.error', action: 'check' })
    expect(state(tool('codex', 'brand_new')).kind).toBe('problem')
  })
  it('asks for a key by the Settings rule, and for a model when the agent needs one', () => {
    const claude = tool('claude', 'available')
    const providerNames = ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN']
    expect(state(claude, row('claude', [['ANTHROPIC_API_KEY', false], ['CLAUDE_CODE_OAUTH_TOKEN', false]], { providerNames }))).toMatchObject({ kind: 'no_key', action: 'key', name: 'ANTHROPIC_API_KEY' })
    expect(state(claude, row('claude', [['ANTHROPIC_API_KEY', false], ['CLAUDE_CODE_OAUTH_TOKEN', true]], { providerNames })).kind).toBe('connected')
    expect(state(tool('codex', 'available'), row('codex', [['HOME', false]], { extraNames: ['HOME'] }))).toMatchObject({ kind: 'no_key', name: 'HOME' })
    expect(state(tool('codex', 'available'), row('codex', [])).kind).toBe('connected')
    expect(state(tool('opencode', 'available'), row('opencode', [], { option: { placeholder: 'p/m' } }))).toMatchObject({ kind: 'problem', action: 'model' })
    expect(state(claude, row('claude', [], { invalid: true }))).toMatchObject({ kind: 'problem', action: 'reconnect' })
  })
  // The npm programs of codex, gemini and copilot are `#!/usr/bin/env node` scripts, which the adapters cannot start;
  // no OpenCode or Grok Build command is confirmed against its adapter.
  it('lists an install command only for a program the adapter can start', () => {
    const listed = Object.entries(AGENT_GUIDES).flatMap(([id, g]) => (g.install === null ? [] : [[id, g.install]]))
    expect(listed).toEqual([['claude', 'npm install -g @anthropic-ai/claude-code@latest']])
  })
  it('orders connected, installed, needs attention, not installed', () => {
    const states = agentStates(setupMixed, settings(row('claude', [['ANTHROPIC_API_KEY', false]], { providerNames: ['ANTHROPIC_API_KEY'] })))
    expect(states.map((s) => s.kind)).toEqual(['connected', 'installed', 'no_key', 'missing', 'missing', 'missing', 'missing'])
  })
  it('folds more than three not installed agents, keeping the two with a bundled graph when nothing else is there', () => {
    const none = foldAgents(agentStates(setupNoAgents, null))
    expect(none.shown.map((s) => s.id)).toEqual(['codex', 'claude'])
    expect(none.folded).toHaveLength(5)
    const mixed = foldAgents(agentStates(setupMixed, null))
    expect(mixed.folded.every((s) => s.kind === 'missing')).toBe(true)
    expect(mixed.shown.some((s) => s.kind === 'missing')).toBe(false)
    expect(foldAgents(agentStates(linux, null).slice(0, 3)).folded).toEqual([])
  })
  it('mentions another part only when something is wrong with it, never Docker', () => {
    expect(partProblems(linux)).toEqual([])
    expect(partProblems(gitMissing)).toEqual(['setup.part.git'])
    expect(partProblems(shellMissing)).toEqual(['setup.part.shell'])
    expect(partProblems(setupWindows)).toEqual([])
  })
})

describe('setup graph cards (F2.11 requirement 11)', () => {
  const ids = (report: CapabilityReport | null, connected: string[] = []) => setupCards(report, new Set(connected)).map((c) => c.id)
  it('offers graphs that run on this system, an agent graph only with its agent connected, Blank last', () => {
    expect(ids(linux)).toEqual([SUGGESTED, 'human-approval', BLANK])
    expect(ids(allAvailable, ['codex'])).toEqual([SUGGESTED, 'human-approval', BLANK])
    expect(ids(allAvailable, ['claude'])).toEqual([SUGGESTED, 'human-approval', 'fix-issue-claude', BLANK])
    expect(ids(withTool(allAvailable, 'git', 'missing'), ['codex', 'claude'])).toEqual([SUGGESTED, 'human-approval', BLANK])
    expect(ids(null)).toEqual([BLANK])
  })
  it('never offers a card the system cannot run', () => {
    for (const c of setupCards(setupWindows, new Set(['codex', 'claude'])).filter((x) => x.id !== BLANK)) expect(TEMPLATES.find((t) => t.id === c.id)!.platforms).toContain('windows')
  })
  it('offers the Windows graphs on Windows and preselects the parallel one', () => {
    expect(ids(setupWindows)).toEqual(['parallel-windows', 'human-approval-windows', BLANK])
    expect(chosenCard(null, setupCards(setupWindows))).toBe('parallel-windows')
  })
  it('offers the Claude Code graph only with the key its template names, and never a Codex graph', () => {
    expect(TEMPLATES.find((t) => t.id === 'fix-issue-claude')!.text).toContain('environment_refs: [ANTHROPIC_API_KEY]')
    const claude = agentState(tool('claude', 'available'), undefined, 'linux')
    const withKey = (name: string, set: boolean) => settings(row('claude', [[name, set]], { providerNames: ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'] }))
    expect([...agentsForGraphs([claude], withKey('ANTHROPIC_API_KEY', true))]).toEqual(['claude'])
    expect([...agentsForGraphs([claude], withKey('CLAUDE_CODE_OAUTH_TOKEN', true))]).toEqual([])
    expect([...agentsForGraphs([claude], null)]).toEqual([])
    expect([...agentsForGraphs([{ ...claude, kind: 'no_key', action: 'key', name: 'ANTHROPIC_API_KEY' }], withKey('ANTHROPIC_API_KEY', true))]).toEqual([])
    expect(SETUP_GRAPHS).not.toContain('dependency-update')
  })
  it('has a title and a sentence for every id it may offer, including the Windows ones', () => {
    for (const id of [...SETUP_GRAPHS, BLANK]) expect(SETUP_GRAPH_TEXT[id], id).toBeDefined()
    expect(SETUP_GRAPHS).toContain('parallel-windows')
    expect(SETUP_GRAPHS).toContain('human-approval-windows')
  })
  it('keeps the picked card while it is offered, else the recommended one, else Blank', () => {
    const cards = setupCards(linux)
    expect(chosenCard(null, cards)).toBe(SUGGESTED)
    expect(chosenCard('human-approval', cards)).toBe('human-approval')
    expect(chosenCard('fix-issue-claude', cards)).toBe(SUGGESTED)
    expect(chosenCard(null, setupCards(null))).toBe(BLANK)
  })
})

describe('setup motion', () => {
  it('turns every animation off under reduced motion', () => {
    const css = readFileSync(join(__dirname, '..', 'src', 'setup.css'), 'utf8')
    expect(css).toMatch(/@media \(prefers-reduced-motion:reduce\)\{\s*\.su \*,\.su \*::before,\.su \*::after\{animation:none !important;transition:none !important\}/)
  })
})

describe('setup create action', () => {
  it('creates Blank with no draft maker, so the editor uses its empty graph', () => {
    expect(setupDraft(BLANK)).toEqual({ usable: true, make: undefined })
  })
  it('creates a template as that template with only its id line changed', () => {
    for (const id of ['fix-issue-claude', SUGGESTED]) {
      const d = setupDraft(id)
      const entry = TEMPLATES.find((t) => t.id === id)!
      expect(d.usable, id).toBe(true)
      if (!d.usable || !d.make) throw new Error(`${id}: no draft maker`)
      expect(d.make('picked.yaml'), id).toBe(templateDraft(entry, 'picked.yaml'))
      expect(d.make('picked.yaml'), id).toContain('id: picked')
    }
  })
  it('refuses a template that is missing or cannot take a new id, instead of creating another graph', () => {
    expect(setupDraft('not-bundled')).toEqual({ usable: false })
    const broken = { ...TEMPLATES[0]!, text: 'schema_version: 0\n' }
    expect(setupDraft(broken.id, [broken])).toEqual({ usable: false })
  })
})

describe('setup create outcome', () => {
  const start = { grant: 'g-old', error: null }
  it('completes setup only when a new document is open', () => {
    expect(createOutcome(start, { grant: 'g-new', error: null, leave: false })).toBe('created')
    expect(createOutcome({ grant: null, error: null }, { grant: 'g-new', error: null, leave: false })).toBe('created')
  })
  it('waits on setup while the save dialog is open or after it was cancelled', () => {
    expect(createOutcome(start, { grant: 'g-old', error: null, leave: false })).toBe('pending')
    expect(createOutcome({ grant: null, error: null }, { grant: null, error: null, leave: false })).toBe('pending')
  })
  it('shows the editor for its unsaved-text prompt, and for a new error but not an old one', () => {
    expect(createOutcome(start, { grant: 'g-old', error: null, leave: true })).toBe('ask')
    const old = { kind: 'open', message: 'earlier' }
    expect(createOutcome({ grant: null, error: old }, { grant: null, error: old, leave: false })).toBe('pending')
    expect(createOutcome({ grant: null, error: old }, { grant: null, error: { kind: 'open', message: 'denied' }, leave: false })).toBe('failed')
  })
})

describe('setup screen', () => {
  afterEach(() => vi.unstubAllGlobals())
  const html = (step: SetupStep, locale: 'en' | 'pl' = 'en', lost = false) => {
    vi.stubGlobal('window', { agentplane: { appVersion: '1.2.3' } })
    return renderToStaticMarkup(
      <I18nProvider locale={locale}>
        <Welcome onCreate={() => undefined} onOpen={() => undefined} onSkip={() => undefined} initialStep={step} lost={lost} />
      </I18nProvider>,
    )
  }
  it('has one h1, three progress segments, a language switch and Skip in the header [F2.11-AC1]', () => {
    const out = html('agents')
    expect(out.match(/<h1/g)).toHaveLength(1)
    expect(out.match(/data-testid="setup-progress-/g)).toHaveLength(3)
    expect(out.match(/aria-current="step"/g)).toHaveLength(1)
    expect(out).toContain('aria-label="Step 2: Connect an agent"')
    expect(out).toContain('data-testid="setup-lang-pl"')
    expect(out).toContain('data-testid="welcome-skip"')
  })
  it('opens on the welcome step with one quiet line, no chips and Next', () => {
    const out = html('welcome')
    expect(out).not.toContain('data-testid="setup-back"')
    expect(out).toContain('Tarmind runs on your computer. You don&#x27;t need an account.')
    expect(out).toContain('Read the issue')
    expect(out).not.toContain('su-chip')
    expect(html('welcome', 'pl')).toContain('Witaj w Tarmind')
  })
  it('never blocks Next while the computer is still being checked', () => {
    const out = html('agents')
    expect(out).toContain('data-testid="setup-checking"')
    expect(out).toMatch(/data-testid="setup-next"(?![^>]*disabled)/)
  })
  it('offers only Start from scratch and Open a file until the report is read', () => {
    const out = html('graph')
    expect(out.match(/data-testid="setup-tpl-/g)).toHaveLength(1)
    expect(out).toContain('Start from scratch')
    expect(out).toContain('data-testid="welcome-open"')
    expect(out).toContain('Create graph')
  })
  it('says in its header when the engine connection is lost, on every step', () => {
    for (const step of ['welcome', 'agents', 'graph'] as const) {
      expect(html(step, 'en', true), step).toMatch(/data-testid="setup-connection-lost"/)
      expect(html(step), step).not.toContain('setup-connection-lost')
    }
  })
  it('marks finished steps and the current step differently', () => {
    const out = html('graph')
    expect(out.match(/class="done"/g)).toHaveLength(2)
    expect(out.match(/class="cur"/g)).toHaveLength(1)
    const css = readFileSync(join(__dirname, '..', 'src', 'setup.css'), 'utf8')
    expect(css).toContain('.su-prog .done i b{transform:scaleX(1);background:var(--muted)}')
    expect(css).toContain('.su-prog .cur i{height:6px;border-radius:3px}')
  })
  it('keeps the check announcement region on every step, so a check that ends early is still announced', () => {
    for (const step of ['welcome', 'agents', 'graph'] as const) {
      const out = html(step)
      expect(out.match(/data-testid="cap-announce"/g), step).toHaveLength(1)
      expect(out, step).toMatch(/role="status" aria-live="polite" data-testid="cap-announce"/)
    }
  })
  it('is translated into Polish', () => {
    const out = html('graph', 'pl')
    expect(out).toContain('Wybierz pierwszy graf')
    expect(out).toContain('Pomiń')
  })
})
