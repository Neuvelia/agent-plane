// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import capabilities from './fixtures/capabilities-linux.json'
import fixIssueOpen from './fixtures/graph-open-fix-issue.json'
import verificationFile from '../src/agentVerification.json'
import { agentRefusal, AGENT_REFUSAL_CODES } from '../src/agentRefusal'
import { verificationOf } from '../src/agentVerification'
import { startRun } from '../src/api'
import type { CapabilityReport, CapabilityTool } from '../src/capabilities'
import type { Definition } from '../src/editor/types'
import { I18nProvider } from '../src/i18n/context'
import { NewRun } from '../src/NewRun'
import { runSummary, shownVersion } from '../src/runSummaryModel'
import type { AgentRow, AgentSettings, RepositoryEntry } from '../src/types'

// F2.14 requirements 7, 8, 9, 9a, 11 and 12 on New run: the confirmation summary of an Agent
// graph (adapter and version, workspace, isolation, environment names set or not, and the
// real-CLI badge read from agentVerification.json), Start and Back, and the engine's typed
// 422 refusals of an Agent start (ADR-0060 decision 4), matched on error.code only.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const linux = capabilities as unknown as CapabilityReport
const withRows = (rows: Record<string, Partial<CapabilityTool>>): CapabilityReport => ({ ...linux, tools: linux.tools.map((t) => ({ ...t, ...(rows[t.id] ?? {}) })) })
const claudeAvailable = withRows({ claude: { kind: 'agent_adapter', status: 'available', version: '2.0.14', reason: '' }, codex: { status: 'available', version: '0.163.0', reason: '' } })

/** The recorded fix-issue graph (one Agent node `fix`, workspace /work/repo, shared) with its adapter and isolation replaced. */
function agentGraph(adapter: string, isolation?: 'worktree'): { text: string; hash: string; definition: Definition; diagnostics: [] } {
  const definition = structuredClone(fixIssueOpen.definition) as unknown as Definition
  definition.nodes.fix!.config = { ...definition.nodes.fix!.config, adapter, ...(isolation ? { isolation } : {}) }
  return { text: fixIssueOpen.text, hash: fixIssueOpen.hash, definition, diagnostics: [] }
}

const row = (id: string, display: string, env: AgentRow['env']): AgentRow => ({ id, display, file: id, source: 'chosen', option: null, model: null, extraNames: [], env, invalid: false })
const settingsWith = (...adapters: AgentRow[]): AgentSettings => ({ catalogue: 'ok', ignored: false, pending: false, adapters })
const claudeSettings = settingsWith(row('claude', 'Claude Code', [{ name: 'ANTHROPIC_API_KEY', set: true }, { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false }]))
const repo: RepositoryEntry = { id: 'r1', label: 'repo', status: 'ready', path: '/work/repo' }

describe('[F2.14-AC2] the real-CLI badge is read from agentVerification.json', () => {
  it('reads every adapter of the file: Codex verified through F1.2, the others open with their own criterion', () => {
    const adapters = verificationFile.adapters as Record<string, { criterion?: string; verified_by?: string; met: boolean }>
    expect(Object.keys(adapters).length).toBeGreaterThan(1)
    for (const [id, entry] of Object.entries(adapters)) {
      const v = verificationOf(id)
      if (entry.met) expect(v, id).toEqual({ kind: 'verified', by: entry.verified_by ?? entry.criterion })
      else expect(v, id).toEqual({ kind: 'unverified', criterion: entry.criterion })
    }
    expect(verificationOf('codex')).toEqual({ kind: 'verified', by: 'F1.2' })
    expect(verificationOf('claude')).toEqual({ kind: 'unverified', criterion: 'F1.2b-AC10' })
  })

  it('follows the file, not a list in code: a met entry drops the badge, an unknown id or file version keeps it', () => {
    const file = { version: 1, adapters: { claude: { criterion: 'F1.2b-AC10', met: true } } }
    expect(verificationOf('claude', file)).toEqual({ kind: 'verified', by: 'F1.2b-AC10' })
    expect(verificationOf('newcli', file)).toEqual({ kind: 'unverified', criterion: null })
    expect(verificationOf('claude', { ...file, version: 2 })).toEqual({ kind: 'unverified', criterion: null })
    expect(verificationOf('claude', { version: 1, adapters: { claude: { criterion: 'F1.2b-AC10', met: 'yes' } } })).toEqual({ kind: 'unverified', criterion: 'F1.2b-AC10' })
    expect(verificationOf('toString', file)).toEqual({ kind: 'unverified', criterion: null })
  })

  it('the renderer names no criterion of its own (requirement 12)', () => {
    for (const f of ['agentVerification.ts', 'runSummaryModel.ts', 'NewRunSummary.tsx']) {
      // Vitest runs from desktop/; under jsdom import.meta.url is not a file URL.
      const text = readFileSync(join(process.cwd(), 'src', f), 'utf8')
      expect(text, f).not.toMatch(/F1\.2[a-z]?-AC\d+/)
    }
  })
})

describe('[F2.14-AC2] the summary model', () => {
  it('lists each adapter once, sorted, with the nodes naming it, the engine version and main\'s environment names', () => {
    const def = agentGraph('claude').definition
    def.nodes.review = { ...def.nodes.fix!, config: { ...def.nodes.fix!.config, adapter: 'codex', workspace: '/elsewhere', isolation: 'worktree' } }
    const s = runSummary(def, claudeAvailable, claudeSettings, [repo])
    expect(s.adapters.map((a) => [a.id, a.nodes, shownVersion(a.tool)])).toEqual([
      ['claude', ['fix'], '2.0.14'],
      ['codex', ['review'], '0.163.0'],
    ])
    expect(s.adapters[0]!.row?.env).toEqual([{ name: 'ANTHROPIC_API_KEY', set: true }, { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false }])
    expect(s.adapters[1]!.row).toBeNull()
    expect(s.nodes.map((n) => [n.node, n.workspace, n.listed?.label ?? null, n.isolation])).toEqual([
      ['fix', '/work/repo', 'repo', 'shared'],
      ['review', '/elsewhere', null, 'worktree'],
    ])
  })

  it('names every adapter of a loop with tiers once, in tier order, and never an empty one (F1.6b)', () => {
    const def = agentGraph('claude').definition
    const { adapter: _, ...config } = def.nodes.fix!.config!
    const tiers = [{ adapter: 'codex', attempts: 1 }, { adapter: 'claude', attempts: 1 }, { adapter: 'codex', attempts: 1 }]
    def.nodes.fix = { ...def.nodes.fix!, config, loop: { max_attempts: 3, tiers, gate: {}, bindings: [] } }
    const s = runSummary(def, claudeAvailable, claudeSettings, [repo])
    expect(s.nodes.map((n) => n.adapters)).toEqual([['codex', 'claude']])
    expect(s.adapters.map((a) => [a.id, a.nodes])).toEqual([['claude', ['fix']], ['codex', ['fix']]])
  })

  it('shows no version for an adapter the engine does not report as available', () => {
    const s = runSummary(agentGraph('claude').definition, linux, null, [])
    expect(s.adapters[0]!.tool).toMatchObject({ kind: 'agent_adapter', status: 'not_configured' })
    expect(shownVersion(s.adapters[0]!.tool)).toBeNull()
    expect(runSummary(agentGraph('claude').definition, null, null, []).adapters[0]!.tool).toBeNull()
  })
})

// The screen over a fake bridge: what POST /runs carried and what the engine answered.
type Answer = { status: number; body: unknown }
function makeBridge(opts: { graph: ReturnType<typeof agentGraph>; report?: CapabilityReport; settings?: AgentSettings; repos?: RepositoryEntry[]; answer?: () => Answer | Promise<Answer> }) {
  const runs: unknown[] = []
  const reads = { capabilities: 0, agents: 0, repositories: 0 }
  const request = vi.fn(async (method: string, path: string, body?: unknown): Promise<Answer> => {
    if (path === '/capabilities') {
      reads.capabilities += 1
      return { status: 200, body: opts.report ?? claudeAvailable }
    }
    if (path === '/graphs/open') return { status: 200, body: opts.graph }
    if (path === '/graphs/validate') return { status: 200, body: { status: 'valid', diagnostics: [] } }
    if (method === 'POST' && path === '/runs') {
      runs.push(body)
      return (opts.answer ?? (() => ({ status: 202, body: { run_id: 'run-1' } })))()
    }
    return { status: 503, body: {} }
  })
  const agentplane = {
    request,
    agentSettings: async () => {
      reads.agents += 1
      return structuredClone(opts.settings ?? claudeSettings)
    },
    repositories: async () => {
      reads.repositories += 1
      return { items: opts.repos ?? [repo], notice: null }
    },
    openGraph: vi.fn(),
    openRecentGraph: vi.fn(),
    recentGraphs: async () => [],
    closeGraph: async () => true,
  }
  return { agentplane, runs, reads }
}

let root: Root
let host: HTMLDivElement
const started = vi.fn()
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  started.mockReset()
})

const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise<void>((r) => setTimeout(r, 0))))
}
const mount = async (bridge: ReturnType<typeof makeBridge>, locale: 'en' | 'pl' = 'en') => {
  Object.assign(window, { agentplane: bridge.agentplane })
  await act(async () =>
    root.render(
      <I18nProvider locale={locale}>
        <NewRun onStarted={started} initialGraph={{ grant: 'G', label: 'fix-issue.yaml' }} />
      </I18nProvider>,
    ),
  )
  await flush()
}
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const click = async (id: string) => {
  await act(async () => q(id)!.click())
  await flush()
}
const fill = async () => {
  for (const input of host.querySelectorAll<HTMLInputElement>('[data-testid="run-input"]')) {
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(input, '#142')
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })
  }
  await flush()
}
const openSummary = async (bridge: ReturnType<typeof makeBridge>, locale: 'en' | 'pl' = 'en') => {
  await mount(bridge, locale)
  await fill()
  await click('run')
}

describe('[F2.14-AC2] New run confirms an Agent graph before it starts', () => {
  it('Run opens the summary instead of starting: adapter and version, workspace, isolation, names set or not, and the badge', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    await openSummary(bridge)
    expect(bridge.runs).toEqual([])
    expect(q('run-summary')).not.toBeNull()
    expect(document.activeElement?.id).toBe('nr-sm-title')
    const adapter = q('summary-adapter-claude')!.textContent!
    expect(adapter).toContain('Claude Code')
    expect(adapter).toContain('version 2.0.14')
    expect(adapter).toContain('Used by fix')
    expect(q('summary-unverified-claude')!.textContent).toContain('Real CLI not yet verified')
    expect(q('summary-unverified-claude')!.textContent).toContain('F1.2b-AC10')
    const env = q('agent-env-claude')!.textContent!
    expect(env).toContain('ANTHROPIC_API_KEY')
    expect(env).toMatch(/CLAUDE_CODE_OAUTH_TOKEN.*not set in the app's environment/)
    expect(q('agent-env-help-claude')).not.toBeNull() // the ADR-0062 remedies for a name that is not set
    const node = q('summary-node-fix')!
    expect(node.textContent).toContain('repo (from your repository list)')
    expect(node.textContent).toContain('/work/repo')
    expect(node.dataset.isolation).toBe('shared')
    expect(q('summary-isolation-fix')!.textContent).toContain('a scope check flags edits only after the fact')
  })

  it('reads the capability report and main\'s agent settings again when the summary opens', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    await mount(bridge)
    const before = { ...bridge.reads }
    await fill()
    await click('run')
    expect(bridge.reads.capabilities).toBe(before.capabilities + 1)
    expect(bridge.reads.agents).toBe(before.agents + 1)
  })

  it('[F2.14a-AC7] shows why the login shell gave nothing for a name that is not set', async () => {
    const settings = settingsWith(row('claude', 'Claude Code', [{ name: 'ANTHROPIC_API_KEY', set: false, reason: 'exit_failed' }]))
    const bridge = makeBridge({ graph: agentGraph('claude'), settings })
    await openSummary(bridge)
    expect(q('agent-env-reason-claude-ANTHROPIC_API_KEY')!.textContent).toBe('The login shell exited with an error. Check your shell startup files.')
    expect(q('agent-env-help-claude')!.textContent).toContain('launchctl setenv NAME')
  })

  it('shows no badge for an adapter whose real CLI is verified, and the worktree isolation as the graph asks', async () => {
    const bridge = makeBridge({ graph: agentGraph('codex', 'worktree'), settings: settingsWith(row('codex', 'Codex', [])) })
    await openSummary(bridge)
    expect(q('summary-adapter-codex')!.textContent).toContain('version 0.163.0')
    expect(q('summary-unverified-codex')).toBeNull()
    expect(q('summary-node-fix')!.dataset.isolation).toBe('worktree')
  })

  it('Back returns to New run without starting; only Start sends POST /runs', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    await openSummary(bridge)
    await click('summary-back')
    expect(q('run-summary')).toBeNull()
    expect(bridge.runs).toEqual([])
    await click('run')
    await click('summary-start')
    expect(bridge.runs).toEqual([{ graph_grant: 'G', inputs: ['issue=#142'] }])
    expect(started).toHaveBeenCalledWith('run-1')
  })

  it('says "Checking agents…" while the engine runs its checks, sends one POST /runs, and the graph cannot change meanwhile', async () => {
    let answer!: (a: Answer) => void
    const bridge = makeBridge({ graph: agentGraph('claude'), answer: () => new Promise<Answer>((r) => (answer = r)) })
    await openSummary(bridge)
    await act(async () => q('summary-start')!.click())
    expect(q('summary-start')!.textContent).toBe('Checking agents…')
    expect((q('summary-back') as HTMLButtonElement).disabled).toBe(true)
    expect((q('choose') as HTMLButtonElement).disabled).toBe(true)
    await act(async () => q('summary-start')!.click()) // no second submit while the engine checks
    expect(bridge.runs).toHaveLength(1)
    await act(async () => answer({ status: 202, body: { run_id: 'run-2' } }))
    await flush()
    expect(started).toHaveBeenCalledWith('run-2')
  })

  it('names unknown environment names when main\'s settings cannot be read, never as set', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    bridge.agentplane.agentSettings = async () => Promise.reject(new Error('main did not answer'))
    await openSummary(bridge)
    expect(q('summary-env-unknown-claude')!.textContent).toContain('could not be read')
    expect(q('agent-env-claude')).toBeNull()
  })

  it('shows the badge and its texts in Polish', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    await openSummary(bridge, 'pl')
    expect(q('summary-unverified-claude')!.textContent).toContain('Prawdziwe CLI jeszcze niezweryfikowane')
    expect(q('summary-start')!.textContent).toBe('Start')
    expect(q('summary-back')!.textContent).toBe('Wstecz')
  })

  it('a graph without Agent nodes starts at once, as in F2.5e', async () => {
    const graph = agentGraph('claude')
    delete (graph.definition.nodes as Record<string, unknown>).fix
    const bridge = makeBridge({ graph })
    await mount(bridge)
    await fill()
    await click('run')
    expect(q('run-summary')).toBeNull()
    expect(bridge.runs).toHaveLength(1)
  })
})

describe('[F2.14-AC2] an empty or unlisted Agent workspace blocks Start (requirement 9)', () => {
  const runButton = () => q('run') as HTMLButtonElement
  const focus = async () => {
    await act(async () => void window.dispatchEvent(new Event('focus')))
    await flush()
  }

  it('a workspace not in the list disables Run, which points at the failed row; nothing opens and nothing is sent', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude'), repos: [{ ...repo, path: '/srv/other' }] })
    await mount(bridge)
    await fill()
    expect(runButton().disabled).toBe(true)
    expect(q('repo-row-fix')!.dataset.tone).toBe('bad')
    expect(runButton().getAttribute('aria-describedby')).toBe(q('repo-row-fix')!.id)
    expect(q('repo-pick-fix')).not.toBeNull() // "Use a repository from your list"
    await act(async () => runButton().click())
    expect(q('run-summary')).toBeNull()
    expect(bridge.runs).toEqual([])
  })

  it('an empty workspace disables Run', async () => {
    const graph = agentGraph('claude')
    graph.definition.nodes.fix!.config = { ...graph.definition.nodes.fix!.config, workspace: '' }
    await mount(makeBridge({ graph }))
    expect(runButton().disabled).toBe(true)
    expect(q('repo-row-fix')!.textContent).toContain('No workspace is set.')
  })

  it('Run waits for the repository list: until it has been read an Agent graph cannot start, a Shell-only graph can', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    bridge.agentplane.repositories = async () => Promise.reject(new Error('main did not answer'))
    await mount(bridge)
    expect(runButton().disabled).toBe(true)
    expect(runButton().getAttribute('aria-describedby')).toBe(q('repo-unread')!.id)
    bridge.agentplane.repositories = async () => ({ items: [repo], notice: null })
    await focus()
    expect(q('repo-unread')).toBeNull()
    expect(runButton().disabled).toBe(false)

    act(() => root.unmount())
    root = createRoot(host)
    const shell = agentGraph('claude')
    delete (shell.definition.nodes as Record<string, unknown>).fix
    const shellBridge = makeBridge({ graph: shell })
    shellBridge.agentplane.repositories = async () => Promise.reject(new Error('main did not answer'))
    await mount(shellBridge)
    expect(q('repo-unread')).toBeNull()
    expect(runButton().disabled).toBe(false)
  })

  it('a list read again while the summary is open that drops the workspace disables Start', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude') })
    await openSummary(bridge)
    expect((q('summary-start') as HTMLButtonElement).disabled).toBe(false)
    bridge.agentplane.repositories = async () => ({ items: [], notice: null })
    await focus()
    expect(q('summary-node-fix')!.textContent).toContain('not in your repository list')
    expect((q('summary-start') as HTMLButtonElement).disabled).toBe(true)
    await act(async () => q('summary-start')!.click())
    expect(bridge.runs).toEqual([])
  })
})

const refused = (code: string, message: string, nodes?: string[]) => () => ({ status: 422, body: { error: { code, message }, ...(nodes ? { nodes } : {}) } })
const startRefused = async (answer: () => Answer) => {
  const bridge = makeBridge({ graph: agentGraph('claude'), answer })
  await openSummary(bridge)
  const reads = { ...bridge.reads }
  await click('summary-start')
  return { bridge, reads }
}

describe('[F2.14-AC3] New run shows the engine\'s refusal of an adapter by its code', () => {
  it('adapter_not_registered: the nodes, the remedy and the engine\'s message, and the report and settings are read again', async () => {
    const message = 'adapter claude is not registered: the engine was started without --claude-bin; in the desktop, choose the Claude Code CLI in Settings, Agents'
    const { bridge, reads } = await startRefused(refused('adapter_not_registered', message, ['fix']))
    const row = q('start-refusal')!
    expect(row.dataset.code).toBe('adapter_not_registered')
    expect(row.textContent).toContain('an agent CLI is not set up in the engine')
    expect(q('refusal-nodes')!.textContent).toContain('fix')
    expect(q('refusal-remedy')!.textContent).toContain('Choose the CLI in Settings → Agents')
    expect(q('refusal-message')!.textContent).toBe(message)
    expect(q('run-summary')).toBeNull()
    expect(started).not.toHaveBeenCalled()
    expect(bridge.reads.capabilities).toBe(reads.capabilities + 1)
    expect(bridge.reads.agents).toBe(reads.agents + 1)
  })

  it('adapter_unavailable: the status and reason codes stay in the engine\'s message, untranslated', async () => {
    const message = 'Claude Code is not available (missing, not_executable): check that the Claude Code CLI named by --claude-bin is installed and runs'
    await startRefused(refused('adapter_unavailable', message, ['fix']))
    expect(q('start-refusal')!.dataset.code).toBe('adapter_unavailable')
    expect(q('start-refusal')!.textContent).toContain('an agent CLI is not available')
    expect(q('refusal-message')!.textContent).toBe(message)
  })

  it('matches on error.code, never on the message', async () => {
    await startRefused(refused('cannot_start', 'adapter_not_registered: adapter_unavailable'))
    expect(q('start-refusal')).toBeNull()
    expect(q('start-error')!.textContent).toContain('adapter_not_registered: adapter_unavailable')
    for (const code of AGENT_REFUSAL_CODES) expect(agentRefusal({ message: '', diagnostics: [], code })?.code).toBe(code)
    expect(agentRefusal({ message: 'workspace_not_registered', diagnostics: [] })).toBeNull()
  })
})

describe('[F2.14-AC9] New run shows a workspace_not_registered refusal', () => {
  const message = "an Agent node's workspace is not a registered repository; add the folder in Settings, Repositories, or choose a listed repository on New run"

  it('names the refused nodes and the remedy, and reads the repository list again', async () => {
    const { bridge, reads } = await startRefused(refused('workspace_not_registered', message, ['a', 'fix']))
    const row = q('start-refusal')!
    expect(row.dataset.code).toBe('workspace_not_registered')
    expect(row.textContent).toContain('an Agent workspace is not a registered repository')
    expect([...q('refusal-nodes')!.querySelectorAll('.tag')].map((t) => t.textContent)).toEqual(['a', 'fix'])
    expect(q('refusal-remedy')!.textContent).toContain('Add the folder in Settings → Repositories')
    expect(q('refusal-message')).toBeNull()
    expect(host.textContent).not.toContain('/work/repo')
    expect(bridge.reads.repositories).toBe(reads.repositories + 1)
  })

  it('in Polish', async () => {
    const bridge = makeBridge({ graph: agentGraph('claude'), answer: refused('workspace_not_registered', message, ['fix']) })
    await openSummary(bridge, 'pl')
    await click('summary-start')
    expect(q('start-refusal')!.textContent).toContain('nie jest zarejestrowanym repozytorium')
  })
})

describe('[F2.14-AC4] New run shows an agent_environment_not_redacted refusal', () => {
  it('shows the names from the engine\'s message and the step that fixes it, with no nodes', async () => {
    const message = "agent environment_refs deliver ANTHROPIC_API_KEY without redaction; add the name to the adapter's extra environment names in Settings, Agents, or start serve with --redact-env NAME, then restart the engine (ADR-0058)"
    await startRefused(refused('agent_environment_not_redacted', message))
    expect(q('start-refusal')!.dataset.code).toBe('agent_environment_not_redacted')
    expect(q('refusal-message')!.textContent).toContain('ANTHROPIC_API_KEY')
    expect(q('refusal-remedy')!.textContent).toContain("extra environment names in Settings → Agents, then restart the engine")
    expect(q('refusal-nodes')).toBeNull()
  })
})

describe('[F2.14-AC9] startRun reads the refused node ids', () => {
  const answer = (body: unknown) => Object.assign(window, { agentplane: { request: async () => ({ status: 422, body }) } })

  it('keeps a list of strings and drops anything else', async () => {
    answer({ error: { code: 'workspace_not_registered', message: 'm' }, nodes: ['a', 'b'] })
    expect(await startRun('G', [])).toEqual({ message: 'm', diagnostics: [], code: 'workspace_not_registered', nodes: ['a', 'b'] })
    answer({ error: { code: 'workspace_not_registered', message: 'm' }, nodes: ['a', 3] })
    expect(await startRun('G', [])).toEqual({ message: 'm', diagnostics: [], code: 'workspace_not_registered' })
    answer({ error: { code: 'cannot_start', message: 'm' } })
    expect(await startRun('G', [])).toEqual({ message: 'm', diagnostics: [], code: 'cannot_start' })
  })
})
