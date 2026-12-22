import { describe, expect, it } from 'vitest'
import fixIssueEvents from './fixtures/fix-issue-failed.json'
import approveEvents from './fixtures/demo-approve.json'
import rejectEvents from './fixtures/demo-reject.json'
import { reduce, reduceAll } from '../src/reducer'
import { clock, defaultSelection, resolveSelection, retryNote, stepOrder, steps, verdict } from '../src/inspector/model'
import type { ApEvent, GraphSummary } from '../src/types'

// F2.5g: the revised inspector's model over recorded engine streams.
// fix-issue-failed.json is recorded by cmd/agentplane/run_inspector_fixture_test.go.

const fixIssue = fixIssueEvents as unknown as ApEvent[]
const approve = approveEvents as unknown as ApEvent[]
const reject = rejectEvents as unknown as ApEvent[]
const fixGraph: GraphSummary = {
  nodes: [
    { id: 'open-pr', type: 'shell' },
    { id: 'review', type: 'human' },
    { id: 'implement', type: 'agent', max_attempts: 3 },
    { id: 'read-issue', type: 'shell' },
  ],
  edges: [
    { from: 'read-issue', to: 'implement' },
    { from: 'implement', to: 'review' },
    { from: 'review', to: 'open-pr' },
  ],
}
const demoGraph: GraphSummary = {
  nodes: [
    { id: 'fast', type: 'shell' },
    { id: 'flaky', type: 'shell', max_attempts: 3 },
    { id: 'approve', type: 'human' },
    { id: 'apply', type: 'shell' },
  ],
  edges: [
    { from: 'fast', to: 'approve' },
    { from: 'flaky', to: 'approve' },
    { from: 'approve', to: 'apply' },
  ],
}

describe('run inspector model', () => {
  // roadmap: F2.5g-AC2
  it('orders steps by data dependency, whatever the file order', () => {
    expect(stepOrder(reduceAll(fixIssue), fixGraph)).toEqual(['read-issue', 'implement', 'review', 'open-pr'])
  })

  // roadmap: F2.5g-AC2
  it('nests the attempts of a loop node with their check reasons and marks the exhausted stop', () => {
    const list = steps(reduceAll(fixIssue), fixGraph)
    const implement = list.find((s) => s.id === 'implement')!
    expect(implement.attempts.map((a) => [a.number, a.state])).toEqual([
      [1, 'failed'],
      [2, 'failed'],
      [3, 'failed'],
    ])
    expect(implement.attempts[0]!.reason).toMatch(/command exited 1/)
    expect(implement.exhausted).toBe(true)
    expect(implement.max).toBe(3)
    expect(list.find((s) => s.id === 'review')!.status).toBe('skipped')
  })

  // roadmap: F2.5g-AC1
  it('says why a run stopped: the node, its check and the attempt count, with the last reason', () => {
    const run = reduceAll(fixIssue)
    const v = verdict(run, steps(run, fixGraph), false)
    expect(v.tone).toBe('bad')
    expect(v.title).toEqual({ key: 'ri.verdict.exhausted', params: { node: 'implement', check: 'tests', count: 3, max: 3 } })
    expect(v.code).toMatch(/command exited 1/)
  })

  // roadmap: F2.5g-AC1
  it('names the running attempt and what the previous one left, and the attempt that comes only if it fails', () => {
    const cut = fixIssue.findIndex((e) => e.type === 'attempt_input' && e.sequence > 10)
    const run = reduceAll(fixIssue.slice(0, cut + 1))
    const list = steps(run, fixGraph)
    expect(verdict(run, list, false).title).toEqual({ key: 'ri.verdict.runningAttempt', params: { node: 'implement', n: 2, max: 3 } })
    expect(list.find((s) => s.id === 'implement')!.upcoming).toBe(3)
    const sel = defaultSelection(list)
    expect(sel).toMatchObject({ kind: 'attempt', node: 'implement' })
  })

  it('opens on the waiting approval, then on the failed attempt, then on the first step', () => {
    const waitingAt = approve.findIndex((e) => e.type === 'approval_requested')
    const waiting = reduceAll(approve.slice(0, waitingAt + 1))
    expect(defaultSelection(steps(waiting, demoGraph))).toEqual({ kind: 'node', node: 'approve' })
    const failed = reduceAll(fixIssue)
    const list = steps(failed, fixGraph)
    expect(defaultSelection(list)).toEqual({ kind: 'attempt', node: 'implement', attempt: list[1]!.attempts[2]!.id })
    expect(defaultSelection(steps(reduceAll(approve), demoGraph))).toEqual({ kind: 'node', node: 'fast' })
  })

  it('keeps a chosen selection while it exists and falls back otherwise', () => {
    const list = steps(reduceAll(fixIssue), fixGraph)
    expect(resolveSelection({ kind: 'node', node: 'review' }, list)).toEqual({ kind: 'node', node: 'review' })
    expect(resolveSelection({ kind: 'overview' }, list)).toEqual({ kind: 'overview' })
    expect(resolveSelection({ kind: 'attempt', node: 'implement', attempt: 'gone' }, list)).toEqual(defaultSelection(list))
  })

  it('words a rejected run by the human decision, and a succeeded one by its step count', () => {
    const rejected = reduceAll(reject)
    expect(verdict(rejected, steps(rejected, demoGraph), false).title).toEqual({ key: 'ri.verdict.rejected', params: { node: 'approve' } })
    const ok = reduceAll(approve)
    expect(verdict(ok, steps(ok, demoGraph), false)).toMatchObject({ tone: 'ok', title: { key: 'ri.verdict.succeeded', params: { count: 4 } } })
  })

  it('says only what a lost connection allows while the run was running', () => {
    const run = reduceAll(approve.slice(0, 6))
    expect(verdict(run, steps(run, demoGraph), true).title.key).toBe('ri.verdict.lost')
  })

  it('notes that a retry reruns only the loop node and its succeeded inputs keep their output', () => {
    expect(retryNote(steps(reduceAll(fixIssue), fixGraph), fixGraph)).toEqual({ node: 'implement', kept: ['read-issue'] })
    expect(retryNote(steps(reduceAll(fixIssue), fixGraph), null)).toBeUndefined()
  })

  it('formats durations like a clock', () => {
    expect([clock(undefined), clock(400), clock(21_000), clock(385_000), clock(3_723_000)]).toEqual([undefined, '<0:01', '0:21', '6:25', '1:02:03'])
  })
})

describe('attempt_diff in the run view', () => {
  // roadmap: F2.5g-AC3
  it('keeps each attempt’s recorded file diffs and summary on that attempt only', () => {
    const run = reduceAll(fixIssue)
    const attempts = run.nodes.implement!.attempts
    expect(attempts.map((a) => a.diff?.files.map((f) => [f.path, f.change, f.addedLines, f.deletedLines]))).toEqual([
      [['internal/graph/range.go', 'modified', 3, 1]],
      [['internal/graph/range.go', 'modified', 3, 1]],
      [['internal/graph/range.go', 'modified', 2, 3]],
    ])
    expect(attempts[0]!.diff!.files[0]!.patch).toContain('+\tif hi == "" { hi = lo } // TODO')
    expect(attempts[2]!.diff!.summary).toMatchObject({ files: 1, omittedFiles: 0 })
  })

  it('ignores a diff naming an unknown attempt and is replay-safe', () => {
    const run = reduceAll(fixIssue)
    const diff = fixIssue.find((e) => e.type === 'attempt_diff')!
    const stray = reduce(run, { ...diff, sequence: run.lastSequence + 1, attempt_id: 'nobody' })
    expect(stray.nodes.implement!.attempts.map((a) => a.diff?.files.length)).toEqual([1, 1, 1])
    expect(reduce(run, diff)).toBe(run)
  })

  it('never turns attempt_diff into an EventLog row', () => {
    const run = reduceAll(fixIssue)
    expect(fixIssue.some((e) => e.type === 'attempt_diff')).toBe(true)
    expect(run.tail.some((row) => row.type === 'attempt_diff')).toBe(false)
  })

  it('reads no diffs from a run recorded without --record-diffs', () => {
    expect(reduceAll(approve).nodes.flaky!.attempts.every((a) => a.diff === undefined)).toBe(true)
  })
})
