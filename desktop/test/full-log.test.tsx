// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import fixIssueEvents from './fixtures/fix-issue-failed.json'
import { listArtifacts } from '../src/api'
import { canOpen, listedNotice, logArtifactsOf, readNotice, stateOf } from '../src/artifacts'
import { RunInspector } from '../src/inspector/RunInspector'
import { createBridge, type BridgeRun } from '../src/storybook/bridge'
import { summaryOf } from '../src/storybook/fixtures'
import type { ApEvent, ArtifactRead, GraphSummary, RunArtifact } from '../src/types'

// F3.5 T5: the run inspector's full Shell log. The list comes from the engine
// (GET /runs/{id} artifacts[]), so a freshly started app shows what the store
// holds; the text comes from main's dedicated read and is shown as text only.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

const events = fixIssueEvents as unknown as ApEvent[]
const runId = events[0]!.run_id
const graph: GraphSummary = {
  nodes: [
    { id: 'read-issue', type: 'shell' },
    { id: 'implement', type: 'agent', max_attempts: 3 },
    { id: 'review', type: 'human' },
    { id: 'open-pr', type: 'shell' },
  ],
  edges: [
    { from: 'read-issue', to: 'implement' },
    { from: 'implement', to: 'review' },
    { from: 'review', to: 'open-pr' },
  ],
}

const STDOUT = `sha256-${'1'.repeat(64)}`
const STDERR = `sha256-${'2'.repeat(64)}`
const artifact = (over: Partial<RunArtifact>): RunArtifact => ({
  artifact_id: STDOUT,
  type: 'log',
  media_type: 'text/plain; charset=utf-8',
  size_bytes: 3145728,
  sha256: '1'.repeat(64),
  stream: 'stdout',
  truncated: false,
  omitted_bytes: 0,
  redactions_applied: false,
  node_id: 'read-issue',
  node_run_id: 'f5f9e496-6911-4acf-9cdb-fcbbf4ba9135',
  attempt_id: '',
  sequence: 7,
  state: 'available',
  ...over,
})
const HOSTILE = '<img src=x onerror="alert(1)"><script>alert(2)</script> first line\n'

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

const q = (sel: string) => host.querySelector<HTMLElement>(sel)
const all = (sel: string) => [...host.querySelectorAll<HTMLElement>(sel)]
const settle = () =>
  act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
const click = async (sel: string) => {
  await act(async () => {
    q(sel)!.click()
  })
  await settle()
}

/** A fresh inspector over a stored, ended run: what the app shows after a restart. */
async function openStoredRun(run: Partial<BridgeRun>) {
  window.tarmind = createBridge({ runs: [{ summary: summaryOf(events, 'failed'), graph, yaml: '', events, ending: 'end', ...run }] })
  await act(async () => {
    root.render(
      <>
        <RunInspector runId={runId} onBack={() => undefined} />
      </>,
    )
  })
  await settle()
  await click('[data-testid="ri-step-read-issue"] > button')
  await click('[data-testid="tab-log"]')
}

describe('full Shell log in the run inspector', () => {
  it('[F3.5-AC1] opens the stored log of a run after a restart, as text, with the first-MiB preview noted', async () => {
    const read: ArtifactRead = { state: 'available', status: 206, text: HOSTILE, shownBytes: 1048576, sizeBytes: 3145728, truncated: true }
    await openStoredRun({ artifacts: [artifact({})], artifactReads: { [STDOUT]: read } })
    expect(q('[data-testid="full-log-state"]')!.dataset.state).toBe('available')
    await click('[data-testid="full-log-open"]')
    const pre = q('[data-testid="full-log-text"]')!
    expect(pre.textContent).toBe(HOSTILE)
    expect(pre.querySelector('img, script')).toBeNull()
    expect(q('[data-testid="full-log-preview"]')!.textContent).toBe('Showing the first 1,048,576 bytes of 3,145,728 bytes.')
  })

  it('[F3.5-AC2] shows a deleted log as missing and still renders the rest of the run', async () => {
    const missing = artifact({ artifact_id: STDERR, stream: 'stderr', state: 'missing', sequence: 8 })
    await openStoredRun({ artifacts: [artifact({}), missing], artifactReads: { [STDOUT]: { state: 'available', status: 206, text: 'ok', shownBytes: 2, sizeBytes: 2, truncated: false } } })
    const states = all('[data-testid="full-log-state"]').map((e) => e.dataset.state)
    expect(states).toEqual(['available', 'missing'])
    const cards = all('[data-testid="full-log-artifact"]')
    expect(cards[1]!.querySelector('[data-testid="full-log-open"]')).toBeNull()
    expect(cards[1]!.querySelector('[data-testid="full-log-notice"]')!.textContent).toMatch(/not in the run history any more/)
    expect(q('[data-testid="node-log"]')!.textContent).toBe('#142 Range parser drops an open upper bound')
    expect(q('[data-testid="run-status"]')!.textContent).toBe('Stopped: implement failed its tests 3 of 3 times')
    expect(q('[role="alert"]')).toBeNull()
  })

  it('[F3.5-AC2] shows a file removed or damaged after listing as missing or damaged, never as text', async () => {
    await openStoredRun({ artifacts: [artifact({})], artifactReads: { [STDOUT]: { state: 'corrupt', status: 409 } } })
    await click('[data-testid="full-log-open"]')
    expect(q('[data-testid="full-log-read-notice"]')!.dataset.state).toBe('corrupt')
    expect(q('[data-testid="full-log-text"]')).toBeNull()
    expect(q('[data-testid="run-status"]')).not.toBeNull()
  })

  it('[F3.5-AC2] renders a log that could not be written as missing, with the rest of the run and no alert', async () => {
    const failed = artifact({ artifact_id: undefined, sha256: undefined, size_bytes: 0, truncated: true, omitted_bytes: 5, failure: 'write_failed', state: 'missing' })
    await openStoredRun({ artifacts: [failed] })
    expect(q('[data-testid="full-log-state"]')!.dataset.state).toBe('missing')
    expect(q('[data-testid="full-log-notice"]')!.textContent).toBe('The log could not be written while the run ran.')
    expect(q('[data-testid="full-log-open"]')).toBeNull()
    expect(q('[data-testid="node-log"]')!.textContent).toBe('#142 Range parser drops an open upper bound')
    expect(q('[data-testid="run-status"]')!.textContent).toBe('Stopped: implement failed its tests 3 of 3 times')
    expect(q('[role="alert"]')).toBeNull()
  })

  it('says no full log was kept when the run has none', async () => {
    await openStoredRun({})
    expect(q('[data-testid="full-log-none"]')!.textContent).toMatch(/Keep full Shell logs/)
  })

  it('shows no full log section for a step that is not a Shell node', async () => {
    await openStoredRun({ artifacts: [artifact({ node_id: 'implement' })] })
    await click('[data-testid="ri-step-implement"] > button')
    await click('[data-testid="tab-log"]')
    expect(q('[data-testid="full-log"]')).toBeNull()
  })
})

describe('check output in the run inspector', () => {
  const output = (over: Partial<RunArtifact>) => artifact({ type: 'test_output', node_id: 'implement', ...over })

  it('[F3.5a-AC9] lists the stored output of a loop step and opens it as text, marking the check before attempt 1', async () => {
    const read: ArtifactRead = { state: 'available', status: 200, text: HOSTILE, shownBytes: 9000, sizeBytes: 9000, truncated: false }
    await openStoredRun({ artifacts: [output({})], artifactReads: { [STDOUT]: read } })
    await click('[data-testid="ri-step-implement"] > button')
    await click('[data-testid="tab-log"]')
    const section = q('[data-testid="check-output"]')!
    expect(section.textContent).toContain('Check output')
    expect(section.textContent).toContain('Before attempt 1')
    await click('[data-testid="full-log-open"]')
    const pre = q('[data-testid="full-log-text"]')!
    expect(pre.textContent).toBe(HOSTILE)
    expect(pre.querySelector('img, script')).toBeNull()
    expect(q('[data-testid="full-log"]')).toBeNull()
  })

  // A baseline that times out, is signalled or is cancelled records no baseline_check and no attempt.
  it('[F3.5a-AC9] lists the output of a loop step whose check before attempt 1 gave no result', async () => {
    const finished = events.find((e) => e.type === 'node_finished' && e.node_id === 'implement')!
    const stopped = [
      ...events.slice(0, events.findIndex((e) => e.type === 'attempt_started')),
      { ...finished, sequence: 8, payload: { status: 'failed', diagnostic_codes: ['baseline_timeout'] } },
      { ...events[events.length - 1]!, sequence: 9 },
    ]
    await openStoredRun({ events: stopped, artifacts: [output({})] })
    await click('[data-testid="ri-step-implement"] > button')
    await click('[data-testid="tab-log"]')
    expect(q('[data-testid="ri-baseline"]')).toBeNull()
    expect(q('[data-testid="check-output"]')!.textContent).toContain('Before attempt 1')
  })

  it('[F3.5a-AC9] shows nothing for a loop step without stored check output', async () => {
    await openStoredRun({ artifacts: [artifact({ node_id: 'implement' })] })
    await click('[data-testid="ri-step-implement"] > button')
    await click('[data-testid="tab-log"]')
    expect(q('[data-testid="check-output"]')).toBeNull()
  })
})

describe('artifact model', () => {
  it('[F3.5-AC2] keeps the logs of one step or attempt and treats an unknown or write-failed record as missing', () => {
    const list = [artifact({}), artifact({ node_id: 'other' }), artifact({ attempt_id: 'a2', sequence: 9 }), artifact({ type: 'diff', sequence: 10 })]
    expect(logArtifactsOf(list, 'read-issue').map((a) => a.sequence)).toEqual([7, 9])
    expect(logArtifactsOf(list, 'read-issue', 'a2').map((a) => a.sequence)).toEqual([9])
    const failed = artifact({ artifact_id: undefined, size_bytes: 0, failure: 'write_failed', state: 'missing' })
    expect([canOpen(failed), listedNotice(failed)]).toEqual([false, 'ri.fullLog.writeFailed'])
    expect(stateOf(artifact({ state: 'expired' as never }))).toBe('missing')
    expect(listedNotice(artifact({ state: 'corrupt' }))).toBe('ri.fullLog.corruptText')
    expect(readNotice('missing')).toBe('ri.fullLog.missingText')
  })

  it('[F3.5-AC2] lists no artifacts for an older engine and fails visibly when the run cannot be read', async () => {
    const bridge = createBridge({ runs: [{ summary: summaryOf(events, 'failed'), graph, yaml: '', events, ending: 'end' }] })
    // An engine before F3.5 answers GET /runs/{id} without `artifacts`.
    const older = <T,>() => Promise.resolve({ status: 200, body: { run: summaryOf(events, 'failed'), graph: '', graph_summary: graph } as T })
    window.tarmind = { ...bridge, request: older }
    expect(await listArtifacts(runId)).toEqual([])
    window.tarmind = bridge
    expect(await listArtifacts('no-such-run')).toBeNull()
  })
})
