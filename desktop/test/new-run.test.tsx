import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import capabilities from './fixtures/capabilities-linux.json'
import configErrorValidate from './fixtures/graph-validate-config-error.json'
import fixIssueOpen from './fixtures/graph-open-fix-issue.json'
import fixIssueValidate from './fixtures/graph-validate-fix-issue.json'
import demoOpen from './fixtures/graph-open-demo.json'
import { engineMaxConcurrency, type CapabilityReport, type CapabilityResult } from '../src/capabilities'
import type { Definition } from '../src/editor/types'
import { I18nProvider } from '../src/i18n/context'
import { agentWorkspace, graphShape, headline, inputFields, inputLines, preflightChecks, tally, type PreflightFacts } from '../src/newRunModel'
import { NewRun, OptionsGroup } from '../src/NewRun'
import type { NewRunPorts } from '../src/newRunPorts'
import { NewRunSession } from '../src/newRunSession'
import { preflightState } from '../src/preflight'

const render = (initialGraph?: { grant: string; label: string }) =>
  renderToStaticMarkup(
    <I18nProvider locale="en">
      <NewRun onStarted={() => undefined} initialGraph={initialGraph} />
    </I18nProvider>,
  )

// Recorded answers of the real engine (scripts/record-graph-fixtures.cjs).
const fixIssue = fixIssueOpen.definition as unknown as Definition
const demo = demoOpen.definition as unknown as Definition
const linux = capabilities as unknown as CapabilityReport
const withCodex: CapabilityResult = { kind: 'ok', report: { ...linux, tools: linux.tools.map((t) => (t.id === 'codex' ? { ...t, status: 'available', version: '0.169.0', reason: '' } : t)) } }
const isolated = (def: Definition): Definition => ({ ...def, nodes: Object.fromEntries(Object.entries(def.nodes).map(([id, n]) => [id, n.type === 'agent' ? { ...n, config: { ...n.config, isolation: 'worktree' } } : n])) })

const facts = (over: Partial<PreflightFacts>): PreflightFacts => ({ chosen: true, validating: false, validation: fixIssueValidate, validationError: null, def: fixIssue, capabilities: withCodex, values: { issue: '#142 Range parser drops an open upper bound' }, ...over })
const tones = (f: PreflightFacts) => preflightChecks(f).map((c) => `${c.id}:${c.tone}`)

describe('New run holds a grant and a file name, never a path', () => {
  it('has no field to type or show a filesystem path', () => {
    const out = render()
    expect(out).not.toContain('data-testid="graph-path"')
    expect(out).not.toContain('/path/to/graph.yaml')
    expect(out).toContain('data-testid="choose"')
  })

  it('shows the file name of a graph chosen on the Inbox, selected, and not its grant', () => {
    const out = render({ grant: 'grant-7', label: 'demo-vertical.yaml' })
    expect(out).toMatch(/<input type="radio"[^>]*checked=""[^>]*\/>.*data-testid="graph-label">demo-vertical.yaml</)
    expect(out).not.toContain('grant-7')
  })

  it('cannot start before a graph is chosen, and says what to do', () => {
    const out = render()
    expect(out).toMatch(/<button[^>]*data-testid="run"[^>]*disabled/)
    expect(out).toContain('Choose a graph')
  })

  it('shows the max concurrency stepper disabled before the capability report is read, and the workspace as the file declares it', () => {
    const out = render()
    expect(out).toMatch(/aria-label="Decrease" data-testid="nr-conc-down" disabled/)
    expect(out).toMatch(/aria-pressed="true" disabled[^>]*>Shared/)
  })
})

describe('New run model over recorded graphs', () => {
  it('lists declared inputs with their type and the nodes they are bound to', () => {
    expect(inputFields(fixIssue)).toEqual([{ name: 'issue', type: 'string', required: true, targets: ['confirm_start', 'fix'], neededBy: ['confirm_start', 'fix'] }])
    // An optional graph input bound to a required node input says which node needs it; the engine decides.
    const optional: Definition = { ...fixIssue, inputs: { issue: { type: 'string' } } }
    expect(inputFields(optional)[0]).toMatchObject({ required: false, neededBy: ['confirm_start', 'fix'] })
    expect(inputFields(demo)).toEqual([])
    expect(inputFields(null)).toEqual([])
  })

  it('starts with name=value lines and leaves empty fields out', () => {
    const fields = inputFields(fixIssue)
    expect(inputLines(fields, { issue: 'a=b c' })).toEqual(['issue=a=b c'])
    expect(inputLines(fields, { issue: '' })).toEqual([])
  })

  it('summarises nodes and kinds as received, and reads the Agent isolation setting', () => {
    expect(graphShape(fixIssue)).toEqual({ nodes: 4, types: ['human', 'agent', 'shell'] })
    expect(agentWorkspace(fixIssue)).toEqual({ agents: 1, isolated: 0 })
    expect(agentWorkspace(isolated(fixIssue))).toEqual({ agents: 1, isolated: 1 })
    expect(agentWorkspace(demo)).toEqual({ agents: 0, isolated: 0 })
  })
})

describe('preflight rows and headline', () => {
  it('the artboard: valid graph, Codex found, input filled, shared working tree', () => {
    const f = facts({})
    expect(tones(f)).toEqual(['graph:ok', 'agent:ok', 'inputs:ok', 'workspace:warn'])
    const counts = tally(preflightChecks(f), [])
    expect(counts).toEqual({ passed: 3, warnings: 1, failed: 0 })
    expect(headline(preflightState(f.validation), f, counts.warnings, 0)).toEqual({ key: 'newrun.head.warnings', params: { count: 1 } })
  })

  // Validation does not check isolation (the engine does at start, F3.1), so the request is neutral, not passed.
  it('every Agent node asks for its own worktree: neutral row, ready to run', () => {
    const f = facts({ def: isolated(fixIssue) })
    expect(tones(f)).toEqual(['graph:ok', 'agent:ok', 'inputs:ok', 'workspace:idle'])
    expect(tally(preflightChecks(f), [])).toEqual({ passed: 3, warnings: 0, failed: 0 })
    expect(headline(preflightState(f.validation), f, tally(preflightChecks(f), []).warnings, 0)).toEqual({ key: 'newrun.head.ready' })
  })

  it('a missing required input and an unconfigured Codex warn; they do not block', () => {
    const f = facts({ values: {}, capabilities: { kind: 'ok', report: linux } })
    expect(tones(f)).toEqual(['graph:ok', 'agent:warn', 'inputs:warn', 'workspace:warn'])
    expect(preflightChecks(f).find((c) => c.id === 'agent')?.detail).toEqual({ key: 'cap.meaning.codex.notConfigured' })
    expect(preflightState(f.validation)).toBe('ready')
  })

  it('asks for Codex only for a graph with an Agent node, and shows it pending until answered', () => {
    expect(tones(facts({ def: demo, validation: { status: 'valid', diagnostics: [] } }))).toEqual(['graph:ok'])
    expect(tones(facts({ capabilities: 'loading' }))[1]).toBe('agent:pending')
    expect(tones(facts({ capabilities: { kind: 'unreachable' } }))[1]).toBe('agent:warn')
  })

  it('an engine error blocks, and the headline counts the errors', () => {
    const f = facts({ def: null, validation: configErrorValidate })
    expect(tones(f)).toEqual(['graph:bad'])
    expect(tally(preflightChecks(f), f.validation!.diagnostics)).toEqual({ passed: 0, warnings: 0, failed: 1 })
    expect(headline(preflightState(f.validation), f, 0, 1)).toEqual({ key: 'newrun.head.blockedBy', params: { count: 1 } })
  })

  it('no graph, checking, and a check that could not reach the engine', () => {
    expect(tones(facts({ chosen: false }))).toEqual(['graph:idle'])
    expect(headline('idle', { chosen: false, validating: false, validation: null }, 0, 0).key).toBe('newrun.head.choose')
    expect(tones(facts({ validating: true, validation: null }))[0]).toBe('graph:pending')
    const lost = facts({ validation: null, validationError: 'the agentplane sidecar is not running', def: null })
    expect(preflightChecks(lost)[0]).toMatchObject({ tone: 'bad', detail: { raw: 'the agentplane sidecar is not running' } })
    expect(headline('idle', lost, 0, 0).key).toBe('newrun.head.unchecked')
  })
})

describe('preflight rows after the second review', () => {
  it('a checked graph whose document cannot be read warns instead of looking ready', () => {
    const f = facts({ def: null })
    expect(tones(f)).toEqual(['graph:ok', 'inputs:warn'])
    expect(headline(preflightState(f.validation), f, tally(preflightChecks(f), []).warnings, 0)).toEqual({ key: 'newrun.head.warnings', params: { count: 1 } })
  })

  it('the workspace row waits for the engine to accept the graph', () => {
    const f = facts({ def: isolated(fixIssue), validation: configErrorValidate })
    expect(preflightChecks(f).map((c) => c.id)).not.toContain('workspace')
  })

  it('counts missing required inputs in the title', () => {
    const def: Definition = { ...fixIssue, inputs: { issue: { type: 'string', required: true }, repo: { type: 'string', required: true } } }
    expect(preflightChecks(facts({ def, values: {} })).find((c) => c.id === 'inputs')).toMatchObject({ title: 'newrun.check.inputs.missing', titleParams: { count: 2 } })
  })
})

describe('Max concurrency stepper starts at the engine value [#209] [F2.5e-AC3] [F2.5e-AC5]', () => {
  const report = (m: unknown): CapabilityResult => ({ kind: 'ok', report: { ...linux, engine: { ...linux.engine, max_concurrency: m as never } } })
  const options = (caps: CapabilityResult | 'loading' | null, concurrency: number | null = null, locked = false) =>
    renderToStaticMarkup(
      <I18nProvider locale="en">
        <OptionsGroup def={null} capabilities={caps} concurrency={concurrency} locked={locked} onStep={() => undefined} />
      </I18nProvider>,
    )
  const buttons = (out: string) => (/role="group" aria-labelledby="nr-conc">([\s\S]*?)<\/div>/.exec(out)?.[1] ?? '').match(/<button[^>]*>/g) ?? []
  const disabled = (out: string) => buttons(out).map((b) => b.includes('disabled=""'))
  const stepper = (out: string) => /id="nr-conc"[\s\S]*?role="group"([\s\S]*?)data-testid="nr-conc-value"[^>]*>([^<]*)</.exec(out)
  const valueTag = (out: string) => /<span[^>]*data-testid="nr-conc-value"[^>]*>/.exec(out)?.[0] ?? ''
  const value = (out: string) => stepper(out)?.[2]

  it('shows the engine default with both bounds and enables both steps inside them', () => {
    const out = options(report({ default: 4, limit: 8 }))
    expect(value(out)).toBe('4')
    expect(valueTag(out)).not.toContain('aria-hidden')
    expect(out).toContain('Engine setting')
    expect(out).toContain('engine default 4, at most 8')
    expect(disabled(out)).toEqual([false, false])
  })

  it('shows a chosen value as this run only and disables the step past each bound', () => {
    const caps = report({ default: 4, limit: 8 })
    const low = options(caps, 1)
    expect(value(low)).toBe('1')
    expect(low).toContain('This run only')
    expect(disabled(low)).toEqual([true, false])
    expect(disabled(options(caps, 8))).toEqual([false, true])
    expect(disabled(options(report({ default: 1, limit: 1 })))).toEqual([true, true])
  })

  it('disables both steps while a run is being started', () => {
    expect(disabled(options(report({ default: 4, limit: 8 }), 2, true))).toEqual([true, true])
  })

  it('shows a dash with both steps disabled when the report is missing, loading, failed or has no field', () => {
    const unknown = [null, 'loading', { kind: 'failed', status: 500 }, { kind: 'unreachable' }, { kind: 'ok', report: linux }] as const
    for (const caps of unknown) {
      const out = options(caps as never, 3)
      expect(value(out), JSON.stringify(caps)).toBe('—')
      expect(valueTag(out), JSON.stringify(caps)).toContain('aria-hidden="true"')
      expect(out, JSON.stringify(caps)).toContain('set when the engine starts')
      expect(disabled(out), JSON.stringify(caps)).toEqual([true, true])
    }
  })

  it('shows a dash for values that are not positive integers, without throwing', () => {
    const invalid = [{ default: 0, limit: 4 }, { default: -1, limit: 4 }, { default: '4', limit: 4 }, { default: 1.5, limit: 4 }, { default: 4, limit: 0 }, { default: 5, limit: 4 }, { default: 4 }, 4, null, 'x', []]
    for (const m of invalid) {
      const out = options(report(m))
      expect(value(out), JSON.stringify(m)).toBe('—')
      expect(valueTag(out), JSON.stringify(m)).toContain('aria-hidden="true"')
    }
  })

  it('engineMaxConcurrency accepts only two positive integers', () => {
    expect(engineMaxConcurrency(linux)).toBeNull()
    expect(engineMaxConcurrency(null)).toBeNull()
    expect(engineMaxConcurrency((report({ default: 2, limit: 6 }) as { report: CapabilityReport }).report)).toEqual({ default: 2, limit: 6 })
    expect(engineMaxConcurrency((report({ default: Number.NaN, limit: 6 }) as { report: CapabilityReport }).report)).toBeNull()
  })
})

// #210 D1=A: the graph file is the contract, so the switch only shows what it declares.
describe('Agent workspace switch is read-only and shows what the graph file declares [#210]', () => {
  const fix = fixIssue.nodes.fix!
  const twoAgents: Definition = { ...fixIssue, nodes: { ...fixIssue.nodes, fix_again: fix } }
  const mixed: Definition = { ...twoAgents, nodes: { ...isolated(twoAgents).nodes, fix_again: fix } }
  const buttons = (def: Definition) => {
    const out = renderToStaticMarkup(
      <I18nProvider locale="en">
        <OptionsGroup def={def} capabilities={null} concurrency={null} locked={false} onStep={() => undefined} />
      </I18nProvider>,
    )
    const group = /role="group" aria-labelledby="nr-ws">([\s\S]*?)<\/div>/.exec(out)?.[1] ?? ''
    return [...group.matchAll(/<button([^>]*)>([^<]*)<\/button>/g)].map(([, attrs = '', label]) => ({ label, pressed: attrs.includes('aria-pressed="true"'), disabled: attrs.includes('disabled=""') }))
  }

  it('presses Worktree, with both buttons disabled, when every Agent node is isolated', () => {
    const def = isolated(twoAgents)
    expect(agentWorkspace(def)).toEqual({ agents: 2, isolated: 2 })
    expect(buttons(def)).toEqual([
      { label: 'Shared', pressed: false, disabled: true },
      { label: 'Worktree', pressed: true, disabled: true },
    ])
  })

  it('presses Shared, with both buttons disabled, when only some Agent nodes are isolated', () => {
    expect(agentWorkspace(mixed)).toEqual({ agents: 2, isolated: 1 })
    expect(buttons(mixed)).toEqual([
      { label: 'Shared', pressed: true, disabled: true },
      { label: 'Worktree', pressed: false, disabled: true },
    ])
  })
})

// The screen reads the capability report on start, so the stepper does not wait for an Agent graph.
describe('New run shows the engine max concurrency with no graph or a Shell-only graph [#209] [F2.5e-AC3]', () => {
  const known: CapabilityResult = { kind: 'ok', report: { ...linux, engine: { ...linux.engine, max_concurrency: { default: 3, limit: 6 } } } }
  const flush = () => new Promise<void>((r) => setTimeout(r, 0))
  const session = (def: Definition) => {
    const reads = { capabilities: 0 }
    const ports: NewRunPorts = {
      openGraph: async () => ({ ok: true, grant: 'G', label: 'g.yaml', exists: true }),
      openRecentGraph: async () => ({ canceled: true }),
      recentGraphs: async () => [],
      closeGraph: async () => true,
      validate: async () => ({ status: 'valid', diagnostics: [] }),
      document: async () => ({ text: 'x', hash: 'h0', definition: def }),
      repositories: async () => [],
      edit: async () => ({ ok: false, code: 'x', message: 'x' }),
      save: async () => ({ kind: 'failed', code: 'x', message: 'x' }),
      start: async () => ({ runId: 'run-1' }),
      capabilities: async () => {
        reads.capabilities += 1
        return known
      },
      agentSettings: async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [] }),
    }
    return { s: new NewRunSession(ports), reads }
  }
  const shown = (s: NewRunSession) => {
    const out = renderToStaticMarkup(
      <I18nProvider locale="en">
        <OptionsGroup def={s.snapshot().def} capabilities={s.snapshot().capabilities} concurrency={s.snapshot().concurrency} locked={false} onStep={() => undefined} />
      </I18nProvider>,
    )
    return /data-testid="nr-conc-value"[^>]*>([^<]*)</.exec(out)?.[1]
  }

  it('shows the engine default before any graph is chosen', async () => {
    const { s, reads } = session(demo)
    s.start()
    await flush()
    expect(shown(s)).toBe('3')
    expect(reads.capabilities).toBe(1)
  })

  it('shows the engine default for a Shell-only graph', async () => {
    const { s } = session(demo)
    expect(agentWorkspace(demo).agents).toBe(0)
    s.start()
    await s.chooseFile()
    await flush()
    expect(s.snapshot().def).toBe(demo)
    expect(shown(s)).toBe('3')
  })

  it('reads the report once, even when an Agent graph is chosen after start', async () => {
    const { s, reads } = session(fixIssue)
    s.start()
    await s.chooseFile()
    await flush()
    expect(shown(s)).toBe('3')
    expect(reads.capabilities).toBe(1)
  })
})
