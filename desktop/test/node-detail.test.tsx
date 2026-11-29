// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import agentEvents from './fixtures/agent-scope-retry.json'
import progressEvents from './fixtures/agent-progress.json'
import redEvents from './fixtures/standalone-gate-red.json'
import { NodePanel } from '../src/NodePanel'
import { I18nProvider } from '../src/i18n/context'
import { reduce, reduceAll, settle, type RunView } from '../src/reducer'
import type { ApEvent } from '../src/types'

// F2.7 node detail in a DOM. Fixtures are engine recordings: agent-progress.json
// (internal/runtime/desktop_progress_fixture_test.go, see agent-progress.yaml),
// agent-scope-retry.json, standalone-gate-red.json and demo-approve.json.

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
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

function show(run: RunView, nodeId: string, kind: string, locale: 'en' | 'pl' = 'en') {
  act(() =>
    root.render(
      <I18nProvider locale={locale}>
        <NodePanel run={run} nodeId={nodeId} kind={kind} />
      </I18nProvider>,
    ),
  )
}

const q = (id: string) => host.querySelector(`[data-testid="${id}"]`)
const all = (id: string) => [...host.querySelectorAll(`[data-testid="${id}"]`)]
const text = (id: string) => q(id)?.textContent ?? ''
const click = (id: string) => act(() => (q(id) as HTMLElement).click())

describe('standalone gate', () => {
  it('shows verdict, check ID, kind, duration, reason, evidence and checked inputs equal to its gate_check [F2.7-AC1]', () => {
    const p = red.find((e) => e.type === 'gate_check')!.payload as Record<string, unknown>
    show(reduceAll(red), 'accept', 'gate')
    const check = q('check-result')!
    expect(check.textContent).toContain(String(p.check_id))
    expect(check.textContent).toContain(String(p.kind))
    expect(check.textContent).toContain(`${Math.round(Number(p.duration_ns) / 1e6)} ms`)
    expect(text('check-reason')).toBe(p.reason)
    expect(all('check-evidence')).toHaveLength((p.evidence as unknown[]).length)
    expect(text('check-inputs')).toBe((p.scope as { checked_inputs: string[] }).checked_inputs.join(', '))
    expect(host.textContent).not.toContain('no correction loop')
  })
})

describe('check scope [F2.7 FR3]', () => {
  it('shows mode, observed count and allowed paths equal to changed_files_scope', () => {
    const checks = scoped.filter((e) => e.type === 'gate_check')
    const c = checks[checks.length - 1]!.payload.changed_files_scope as { mode: string; allowed_paths: string[]; observed_count: number }
    show(reduceAll(scoped), 'work', 'agent')
    expect(text('check-scope-mode')).toBe(c.mode)
    expect(text('check-observed-count')).toBe(String(c.observed_count))
    expect(text('check-allowed-paths')).toBe(c.allowed_paths.join(', '))
  })

  it('says "redacted" and lists no path when scope_redacted is set', () => {
    const events = scoped.map((e) => (e.type === 'gate_check' ? { ...e, payload: { ...e.payload, changed_files_scope: { mode: 'deny', allowed_paths: ['SECRET/'], scope_redacted: true, observed_count: 1 } } } : e))
    show(reduceAll(events), 'work', 'agent')
    expect(text('check-allowed-paths')).toBe('redacted')
    expect(host.textContent).not.toContain('SECRET/')
  })
})

describe('facts header [F2.7 FR1]', () => {
  it('shows node-run ID, start, end, duration and adapter from the events', () => {
    const run = reduceAll(progress)
    show(run, 'work', 'agent')
    const started = progress.find((e) => e.type === 'node_started')!
    expect(text('fact-node-run')).toBe(started.node_run_id)
    expect(text('fact-started')).not.toBe('unknown')
    expect(text('fact-finished')).not.toBe('unknown')
    expect(text('fact-duration')).not.toBe('running')
    const evidence = progress.find((e) => e.type === 'node_evidence')!.payload
    expect(text('fact-adapter')).toBe(`${evidence.adapter_id} ${evidence.adapter_version}`)
  })

  it('shows no duration and no end for a node that is still running', () => {
    const i = progress.findIndex((e) => e.type === 'node_finished')
    show(reduceAll(progress.slice(0, i)), 'work', 'agent')
    expect(text('fact-duration')).toBe('running')
    expect(text('fact-finished')).toBe('running')
  })
})

describe('attempt tabs [F2.7 FR4]', () => {
  it('read "Attempt N, outcome" in text in EN and PL', () => {
    show(reduceAll(scoped), 'work', 'agent')
    expect(text('attempt-tab-1')).toBe('Attempt 1, rejected')
    expect(text('attempt-tab-2')).toBe('Attempt 2, accepted')
    expect(q('attempt-tab-2')!.getAttribute('aria-pressed')).toBe('true')
    show(reduceAll(scoped), 'work', 'agent', 'pl')
    expect(text('attempt-tab-1')).toBe('Próba 1, rejected')
  })

  it('label an unfinished attempt of an interrupted run "interrupted"', () => {
    const i = scoped.findIndex((e) => e.type === 'attempt_started' && e.payload.number === 2)
    show(settle(reduceAll(scoped.slice(0, i + 1)), false), 'work', 'agent')
    expect(text('attempt-tab-2')).toBe('Attempt 2, interrupted')
  })
})

describe('changed files and diff summary [F2.7 FR5-FR7]', () => {
  it('lists the observed files of each attempt with the count and the Git label', () => {
    show(reduceAll(scoped), 'work', 'agent')
    click('attempt-tab-1')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['outside.go', 'src/a.go'])
    expect(text('files-observed')).toContain('Observed by Git')
    expect(text('files-count')).toBe('2 files')
    click('attempt-tab-2')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['outside.go', 'src/a.go', 'src/b.go'])
    expect(text('files-count')).toBe('3 files')
  })

  it('summarizes counts with the engine-listed out-of-scope count and records no contents', () => {
    show(reduceAll(scoped), 'work', 'agent')
    click('attempt-tab-1')
    expect(text('diff-outside')).toBe('1 file listed out of scope by the engine')
    expect(text('diff-no-contents')).toBe('File contents are not recorded.')
    expect(host.querySelector('.diff, [data-testid="diff-row"]')).toBeNull()
  })

  it('says "not observed" for a Shell node, never 0 files', () => {
    show(reduceAll(approve), 'flaky', 'shell')
    expect(text('files-not-observed')).toContain('Shell')
    expect(host.textContent).not.toContain('0 files')
  })

  it('keeps node-level evidence of a node without a loop', () => {
    show(reduceAll(progress), 'work', 'agent')
    expect(all('observed-file').map((e) => e.textContent)).toEqual(['src/a.go'])
  })

  it('lists provider-reported changes apart, and they never change the observed count', () => {
    show(reduceAll(progress), 'work', 'agent')
    expect(text('files-reported')).toContain('Reported by the agent (not verified)')
    expect(all('reported-file').map((e) => e.textContent)).toEqual(['src/a.go (update)', 'src/claimed.go (add)'])
    expect(text('files-count')).toBe('1 file')
    show(reduceAll(progress.filter((e) => e.type !== 'file_changed')), 'work', 'agent')
    expect(q('files-reported')).toBeNull()
    expect(text('files-count')).toBe('1 file')
  })
})

describe('activity [F2.7 FR8-FR9]', () => {
  it('lists items in stream order, merging text by source and tool calls and commands by ID', () => {
    show(reduceAll(progress), 'work', 'agent')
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
    show(reduce(reduceAll(progress), omitted), 'work', 'agent')
    click('tab-activity')
    expect(text('activity-omitted')).toBe('Some progress was not recorded: 7 events left out of the run history, 3 events not delivered live.')
  })

  it('says progress was not recorded for a node without progress', () => {
    show(reduceAll(approve), 'fast', 'shell')
    click('tab-activity')
    expect(text('activity-none')).toBe('Progress was not recorded for this node.')
  })

  it('shows a tool call left in progress in a finished run as unfinished', () => {
    const events = progress.filter((e) => e.type !== 'tool_call_finished')
    show(reduceAll(events), 'work', 'agent')
    click('tab-activity')
    expect(all('activity-item')[2]!.textContent).toContain('Tool read_file · unfinished')
  })

  it('renders hostile text as text and creates no element', () => {
    const delta = progress.find((e) => e.type === 'text_delta')!
    const hostile: ApEvent = { ...delta, sequence: 1000, payload: { source_id: 'x', text: '<img src=x onerror=alert(1)>' } }
    show(reduce(reduceAll(progress), hostile), 'work', 'agent')
    click('tab-activity')
    expect(host.querySelector('img')).toBeNull()
    expect(host.textContent).toContain('<img src=x onerror=alert(1)>')
  })
})

describe('attempt input summary [F2.7 FR15]', () => {
  it('shows the 12-character fingerprint prefix and the intended scope of each attempt', () => {
    const inputs = scoped.filter((e) => e.type === 'attempt_input').map((e) => e.payload as { task_fingerprint: string; intended_scope: string[] })
    show(reduceAll(scoped), 'work', 'agent')
    for (const [i, input] of inputs.entries()) {
      click(`attempt-tab-${i + 1}`)
      expect(text('attempt-fingerprint')).toBe(input.task_fingerprint.slice(0, 12))
      expect(text('attempt-scope')).toBe(input.intended_scope.join(', '))
    }
  })

  it('adds a "Task input" row to Compare stating fingerprint equality [F2.7-AC2]', () => {
    show(reduceAll(scoped), 'work', 'agent')
    click('tab-compare')
    expect(text('cmp-task-input')).toBe('Task inputSame task (equal fingerprints)')
  })

  it('says scope omitted when the engine omitted it', () => {
    const events = scoped.map((e) => (e.type === 'attempt_input' ? { ...e, payload: { ...e.payload, scope_omitted: true } } : e))
    show(reduceAll(events), 'work', 'agent')
    expect(text('attempt-scope')).toBe('scope omitted')
  })
})

describe('log truncation [F2.7 FR16]', () => {
  const chunk = (seq: number, chars: number): ApEvent => ({ ...approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!, sequence: seq, type: 'log_chunk', payload: { stream: 'stdout', data: btoa('x'.repeat(chars)) } })

  it('says earlier output is not shown, with the dropped size, past the 64 KiB cap', () => {
    let run = reduceAll(approve)
    run = reduce(run, chunk(10_000, 40 * 1024))
    run = reduce(run, chunk(10_001, 40 * 1024))
    show(run, 'fast', 'shell')
    click('tab-log')
    const dropped = run.nodes.fast!.logDroppedChars!
    expect(dropped).toBeGreaterThan(0)
    expect(text('log-dropped')).toContain(`${new Intl.NumberFormat('en').format(dropped)} characters`)
  })

  it('shows no marker below the cap', () => {
    show(reduceAll(approve), 'fast', 'shell')
    click('tab-log')
    expect(q('log-dropped')).toBeNull()
  })
})
