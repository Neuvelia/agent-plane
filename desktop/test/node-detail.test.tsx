// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import agentEvents from './fixtures/agent-scope-retry.json'
import progressEvents from './fixtures/agent-progress.json'
import redEvents from './fixtures/standalone-gate-red.json'
import { I18nProvider } from '../src/i18n/context'
import { formatDateTime } from '../src/i18n'
import { formatDuration } from '../src/insight'
import { InspectorBody } from '../src/inspector/Body'
import { reduce, reduceAll, settle, type RunView } from '../src/reducer'
import { createBridge } from '../src/storybook/bridge'
import { agentProgressGraph, agentScopeGraph, demoGraph, standaloneGateGraph } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'

// F2.7 node detail in a DOM, as the revised run inspector shows it (F2.5g, ADR-0072):
// a step or an attempt is chosen on the "What happened" timeline, and its detail has
// Summary, Log, Data, Activity, Compare and Facts tabs. Fixtures are engine recordings:
// agent-progress.json (internal/runtime/desktop_progress_fixture_test.go, see
// agent-progress.yaml), agent-scope-retry.json, standalone-gate-red.json and demo-approve.json.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const approve = approveEvents as unknown as ApEvent[]
const scoped = agentEvents as unknown as ApEvent[]
const progress = progressEvents as unknown as ApEvent[]
const red = redEvents as unknown as ApEvent[]

let root: Root
let host: HTMLDivElement
beforeEach(() => {
  // The step summary reads recorded values from the bridge; no run is known to it here.
  window.agentplane = createBridge({ runs: [] })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

function render(run: RunView, graph: GraphSummary, locale: 'en' | 'pl') {
  act(() =>
    root.render(
      <I18nProvider locale={locale}>
        <InspectorBody run={run} graph={graph} yaml="" lost={false} />
      </I18nProvider>,
    ),
  )
}

const q = (id: string) => host.querySelector(`[data-testid="${id}"]`)
const all = (id: string) => [...host.querySelectorAll(`[data-testid="${id}"]`)]
const text = (id: string) => q(id)?.textContent ?? ''
const click = (id: string) => act(() => (q(id) as HTMLElement).click())

/** Shows a step chosen on the timeline. */
function show(run: RunView, graph: GraphSummary, nodeId: string, locale: 'en' | 'pl' = 'en') {
  render(run, graph, locale)
  act(() => host.querySelector<HTMLElement>(`[data-testid="ri-step-${nodeId}"] > button`)!.click())
}

/** Shows attempt `n` of the only loop node of the graph, chosen on the timeline. */
function showAttempt(run: RunView, graph: GraphSummary, n: number, locale: 'en' | 'pl' = 'en') {
  render(run, graph, locale)
  click(`ri-attempt-${n}`)
}

describe('standalone gate', () => {
  it('shows verdict, check ID, kind, duration, reason, evidence and checked inputs equal to its gate_check [F2.7-AC1]', () => {
    const p = red.find((e) => e.type === 'gate_check')!.payload as Record<string, unknown>
    show(reduceAll(red), standaloneGateGraph, 'accept')
    // The check is shown with CheckCard; its ID heads the section (owner decision 2026-12-19, D1).
    expect(text('ri-check-sec')).toContain(String(p.check_id))
    expect(q('ri-check')!.querySelector('[role="img"]')!.getAttribute('aria-label')).toBe('Red')
    expect(text('check-kind')).toBe(String(p.kind))
    expect(text('check-duration')).toBe(`${Math.round(Number(p.duration_ns) / 1e6)} ms`)
    expect(text('ri-check-reason')).toBe(p.reason)
    expect(all('check-evidence')).toHaveLength((p.evidence as unknown[]).length)
    expect(text('check-inputs')).toBe((p.scope as { checked_inputs: string[] }).checked_inputs.join(', '))
  })
})

describe('check scope [F2.7 FR3]', () => {
  it('shows mode, observed count and allowed paths equal to changed_files_scope', () => {
    const checks = scoped.filter((e) => e.type === 'gate_check')
    const c = checks[checks.length - 1]!.payload.changed_files_scope as { mode: string; allowed_paths: string[]; observed_count: number }
    showAttempt(reduceAll(scoped), agentScopeGraph, 2)
    expect(text('check-scope-mode')).toBe(c.mode)
    expect(text('check-observed-count')).toBe(String(c.observed_count))
    expect(text('check-allowed-paths')).toBe(c.allowed_paths.join(', '))
  })

  it('says "redacted" and lists no path when scope_redacted is set', () => {
    const events = scoped.map((e) => (e.type === 'gate_check' ? { ...e, payload: { ...e.payload, changed_files_scope: { mode: 'deny', allowed_paths: ['SECRET/'], scope_redacted: true, observed_count: 1 } } } : e))
    showAttempt(reduceAll(events), agentScopeGraph, 2)
    expect(text('check-allowed-paths')).toBe('redacted')
    expect(host.textContent).not.toContain('SECRET/')
  })
})

describe('facts header [F2.7 FR1]', () => {
  it('shows node-run ID, start, end, duration and adapter from the events', () => {
    const run = reduceAll(progress)
    show(run, agentProgressGraph, 'work')
    click('tab-facts')
    const started = progress.find((e) => e.type === 'node_started')!
    const finished = progress.find((e) => e.type === 'node_finished')!
    expect(text('fact-node-run')).toBe(started.node_run_id)
    expect(text('fact-started')).toBe(formatDateTime('en', started.timestamp))
    expect(text('fact-finished')).toBe(formatDateTime('en', finished.timestamp))
    expect(text('fact-duration')).toBe(formatDuration(finished.payload.duration_ms as number, 'en'))
    const evidence = progress.find((e) => e.type === 'node_evidence')!.payload
    expect(text('fact-adapter')).toBe(`${evidence.adapter_id} ${evidence.adapter_version}`)
  })

  it('shows no duration and no end for a node that is still running', () => {
    const i = progress.findIndex((e) => e.type === 'node_finished')
    show(reduceAll(progress.slice(0, i)), agentProgressGraph, 'work')
    click('tab-facts')
    expect(text('fact-duration')).toBe('running')
    expect(text('fact-finished')).toBe('running')
  })
})

// F2.7 FR4 attempt tabs are replaced by attempts on the timeline (ADR-0072 amendment, owner decision 2026-12-19, D1).
describe('attempt selection on the timeline [F2.7 FR4]', () => {
  it('lists each attempt with its outcome in text in EN and PL, and marks the chosen one', () => {
    showAttempt(reduceAll(scoped), agentScopeGraph, 2)
    expect(q('ri-attempt-1')!.getAttribute('data-state')).toBe('failed')
    expect(text('ri-attempt-1')).toContain('Attempt 1')
    expect(q('ri-attempt-2')!.getAttribute('data-state')).toBe('passed')
    expect(text('ri-attempt-2')).toContain('Attempt 2')
    expect(q('ri-attempt-2')!.getAttribute('aria-current')).toBe('step')
    expect(q('ri-attempt-1')!.getAttribute('aria-current')).toBeNull()
    expect(text('attempt')).toContain('Attempt 2 of 3')
    showAttempt(reduceAll(scoped), agentScopeGraph, 1, 'pl')
    expect(text('ri-attempt-1')).toContain('Próba 1')
    expect(text('attempt')).toContain('Próba 1 z 3')
  })

  it('label an unfinished attempt of an interrupted run "interrupted"', () => {
    const i = scoped.findIndex((e) => e.type === 'attempt_started' && e.payload.number === 2)
    showAttempt(settle(reduceAll(scoped.slice(0, i + 1)), false), agentScopeGraph, 2)
    expect(q('ri-attempt-2')!.getAttribute('data-state')).toBe('interrupted')
    expect(text('ri-attempt-2')).toContain('Interrupted before its check')
    // The chosen attempt is not shown as one still running.
    expect(q('attempt')!.getAttribute('data-live')).toBeNull()
    expect(host.textContent).not.toContain('In progress')
  })
})

describe('changed files and diff summary [F2.7 FR5-FR7]', () => {
  it('lists the observed files of each attempt with the count and the Git label', () => {
    showAttempt(reduceAll(scoped), agentScopeGraph, 1)
    click('tab-facts')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['outside.go', 'src/a.go'])
    expect(text('files-observed')).toContain('Observed by Git')
    expect(text('files-count')).toBe('2 files')
    click('ri-attempt-2')
    click('tab-facts')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['outside.go', 'src/a.go', 'src/b.go'])
    expect(text('files-count')).toBe('3 files')
  })

  it('summarizes counts with the engine-listed out-of-scope count and records no contents', () => {
    showAttempt(reduceAll(scoped), agentScopeGraph, 1)
    click('tab-facts')
    expect(text('diff-outside')).toBe('1 file listed out of scope by the engine')
    expect(text('diff-no-contents')).toBe('File contents are not recorded.')
    // Counts only: no element anywhere carries a diff (patch rows, hunks, +/- lines).
    expect(host.querySelector('[class*="diff"], [data-testid*="diff-row"], [data-testid*="hunk"], [data-testid="ri-patch"], ins, del')).toBeNull()
  })

  it('says "not observed" for a Shell node, never 0 files', () => {
    showAttempt(reduceAll(approve), demoGraph, 2)
    click('tab-facts')
    expect(text('files-not-observed')).toContain('Shell')
    expect(host.textContent).not.toContain('0 files')
  })

  it('says a check that could not inspect Git did not determine the observed count, never 0', () => {
    // The payload the engine emits in warn mode when Git inspection fails
    // (internal/gate/changed_files.go indeterminateChangedFiles): observed_count is its zero value.
    const last = scoped.filter((e) => e.type === 'gate_check')[1]!
    const indeterminate = scoped.map((e) =>
      e === last
        ? { ...e, payload: { check_result_version: 1, scope: { checked_inputs: ['candidate'] }, duration_ns: 0, check_id: 'scope', kind: 'changed_files_scope', verdict: 'green', reason: 'changed_files_scope_indeterminate', evidence: [{ kind: 'changed_files_scope', reference: { kind: 'diff', state: 'unavailable', reason: 'git_inspection_failed' }, source: 'git' }], changed_files_scope: { mode: 'warn', allowed_paths: ['src/'], scope_redacted: false, baseline_head: 'unavailable', observed_count: 0 } } }
        : e,
    )
    showAttempt(reduceAll(indeterminate), agentScopeGraph, 2)
    expect(text('check-observed-count')).toBe('not determined')
    expect(text('ri-check')).not.toMatch(/\b0 files?\b/)
  })

  it('never lists a provider-reported node_evidence entry as observed by Git', () => {
    const events = progress.map((e) => (e.type === 'node_evidence' ? { ...e, payload: { ...e.payload, changed_files: [{ path: 'src/a.go', provenance: 'observed' }, { path: 'claimed.go', provenance: 'reported' }] } } : e))
    show(reduceAll(events), agentProgressGraph, 'work')
    click('tab-facts')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['src/a.go'])
    expect(text('files-count')).toBe('1 file')
  })

  it('words "not observed" for the node, by node type and state', () => {
    show(reduceAll(red), standaloneGateGraph, 'accept')
    click('tab-facts')
    expect(text('files-not-observed')).toBe('Not observed: this node type does not change files.')
    // A step that has not started has no tabs: it says why it did not run and lists no files.
    const agentApply = { ...demoGraph, nodes: demoGraph.nodes.map((n) => (n.id === 'apply' ? { ...n, type: 'agent' } : n)) }
    const i = approve.findIndex((e) => e.type === 'node_started' && e.node_id === 'apply')
    show(reduceAll(approve.slice(0, i)), agentApply, 'apply')
    expect(text('ri-node-text')).toBe('Waits for approve.')
    expect(q('tab-facts')).toBeNull()
    expect(q('files-count')).toBeNull()
    expect(host.textContent).not.toContain('this attempt')
  })

  it('marks the reported list as possibly incomplete when activity was dropped', () => {
    const delta = progress.find((e) => e.type === 'text_delta')!
    const flood = Array.from({ length: 250 }, (_, k): ApEvent => ({ ...delta, sequence: 1000 + k, payload: { source_id: `s${k}`, text: 'x' } }))
    show(reduceAll([...progress, ...flood]), agentProgressGraph, 'work')
    click('tab-facts')
    expect(text('files-reported-dropped')).toContain('may be incomplete')
  })

  it('keeps node-level evidence of a node without a loop', () => {
    show(reduceAll(progress), agentProgressGraph, 'work')
    click('tab-facts')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['src/a.go'])
  })

  it('lists provider-reported changes apart, and they never change the observed count', () => {
    show(reduceAll(progress), agentProgressGraph, 'work')
    click('tab-facts')
    expect(text('files-reported')).toContain('Reported by the agent (not verified)')
    expect(all('reported-file').map((e) => e.textContent)).toEqual(['src/a.go (update)', 'src/claimed.go (add)'])
    expect(text('files-count')).toBe('1 file')
    show(reduceAll(progress.filter((e) => e.type !== 'file_changed')), agentProgressGraph, 'work')
    click('tab-facts')
    expect(q('files-reported')).toBeNull()
    expect(text('files-count')).toBe('1 file')
  })
})

describe('activity [F2.7 FR8-FR9]', () => {
  it('lists items in stream order, merging text by source and tool calls and commands by ID', () => {
    show(reduceAll(progress), agentProgressGraph, 'work')
    click('tab-activity')
    const items = all('activity-item')
    expect(items.map((e) => e.getAttribute('data-kind'))).toEqual(['status', 'text', 'tool', 'command', 'file', 'file', 'text', 'status'])
    expect(items[1]!.textContent).toContain('Reading src/a.go. Updating it now.')
    expect(items[2]!.textContent).toContain('Tool read_file · completed')
    expect(items[3]!.textContent).toContain('exit 0')
  })

  it('shows progress_omitted with its counts', () => {
    const last = progress[progress.length - 1]!
    const omitted: ApEvent = { ...last, node_id: undefined, sequence: last.sequence + 1, type: 'progress_omitted', payload: { retained_events: 7, retained_bytes: 70, live_events: 3, live_bytes: 30, live_stopped: false } }
    show(reduce(reduceAll(progress), omitted), agentProgressGraph, 'work')
    click('tab-activity')
    expect(text('activity-omitted')).toBe('Some progress of this run was not recorded: 7 events left out of the run history, 3 events not delivered live.')
  })

  it('says progress was not recorded for a run older than normalized progress (schema below 3)', () => {
    show(reduceAll(approve.map((e) => ({ ...e, event_schema_version: 2 }))), demoGraph, 'fast')
    click('tab-activity')
    expect(text('activity-none')).toBe('Progress was not recorded: this run predates normalized progress events.')
  })

  it('makes long message text reachable by keyboard', () => {
    show(reduceAll(progress), agentProgressGraph, 'work')
    click('tab-activity')
    for (const pre of host.querySelectorAll('[data-testid="activity-item"] pre')) {
      expect(pre.getAttribute('tabindex')).toBe('0')
      expect(pre.getAttribute('aria-label')).toMatch(/^Message \d+$/)
    }
  })

  it('says progress was not recorded for a node without progress', () => {
    show(reduceAll(approve), demoGraph, 'fast')
    click('tab-activity')
    expect(text('activity-none')).toBe('Progress was not recorded for this node.')
  })

  it('shows a tool call left in progress in a finished run as unfinished', () => {
    const events = progress.filter((e) => e.type !== 'tool_call_finished')
    show(reduceAll(events), agentProgressGraph, 'work')
    click('tab-activity')
    expect(all('activity-item')[2]!.textContent).toContain('Tool read_file · unfinished')
  })

  it('renders hostile text as text and creates no element', () => {
    const delta = progress.find((e) => e.type === 'text_delta')!
    const hostile: ApEvent = { ...delta, sequence: 1000, payload: { source_id: 'x', text: '<img src=x onerror=alert(1)>' } }
    show(reduce(reduceAll(progress), hostile), agentProgressGraph, 'work')
    click('tab-activity')
    expect(host.querySelector('img')).toBeNull()
    expect(host.textContent).toContain('<img src=x onerror=alert(1)>')
  })
})

describe('attempt input summary [F2.7 FR15]', () => {
  it('shows the 12-character fingerprint prefix and the intended scope of each attempt', () => {
    const inputs = scoped.filter((e) => e.type === 'attempt_input').map((e) => e.payload as { task_fingerprint: string; intended_scope: string[] })
    render(reduceAll(scoped), agentScopeGraph, 'en')
    for (const [i, input] of inputs.entries()) {
      click(`ri-attempt-${i + 1}`)
      click('tab-facts')
      expect(text('attempt-fingerprint')).toBe(input.task_fingerprint.slice(0, 12))
      expect(text('attempt-scope')).toBe(input.intended_scope.join(', '))
    }
  })

  it('adds a "Task input" row to Compare stating fingerprint equality [F2.7-AC2]', () => {
    showAttempt(reduceAll(scoped), agentScopeGraph, 2)
    click('tab-compare')
    expect(text('cmp-task-input')).toBe('Task inputSame task (equal fingerprints)')
  })

  it('says scope omitted when the engine omitted it', () => {
    const events = scoped.map((e) => (e.type === 'attempt_input' ? { ...e, payload: { ...e.payload, scope_omitted: true } } : e))
    showAttempt(reduceAll(events), agentScopeGraph, 2)
    click('tab-facts')
    expect(text('attempt-scope')).toBe('scope omitted')
  })
})

describe('log truncation [F2.7 FR16]', () => {
  const chunk = (seq: number, chars: number): ApEvent => ({ ...approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!, sequence: seq, type: 'log_chunk', payload: { stream: 'stdout', data: btoa('x'.repeat(chars)) } })

  it('says earlier output is not shown, with the dropped size, past the 64 KiB cap', () => {
    let run = reduceAll(approve)
    run = reduce(run, chunk(10_000, 40 * 1024))
    run = reduce(run, chunk(10_001, 40 * 1024))
    show(run, demoGraph, 'fast')
    click('tab-log')
    const dropped = run.nodes.fast!.logDroppedChars!
    expect(dropped).toBeGreaterThan(0)
    expect(text('log-dropped')).toContain(`${new Intl.NumberFormat('en').format(dropped)} characters`)
  })

  it('shows no marker below the cap', () => {
    show(reduceAll(approve), demoGraph, 'fast')
    click('tab-log')
    expect(q('log-dropped')).toBeNull()
  })
})
