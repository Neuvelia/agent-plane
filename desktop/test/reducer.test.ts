import { describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import rejectEvents from './fixtures/demo-reject.json'
import { MAX_LOG_CHARS, classifyEnd, streamLost, displayStatus, initialRun, nodeView, pendingApprovals, presentRun, reduce, reduceAll, settle } from '../src/reducer'
import type { ApEvent } from '../src/types'

// Both fixtures are real event streams recorded from `tarmind run
// .agents/graphs/demo-vertical.yaml --approve|--reject approve --json`.
const approve = approveEvents as unknown as ApEvent[]
const reject = rejectEvents as unknown as ApEvent[]

function firstIndex(events: ApEvent[], pred: (e: ApEvent) => boolean): number {
  const i = events.findIndex(pred)
  expect(i).toBeGreaterThanOrEqual(0)
  return i
}

describe('demo run reduced from events', () => {
  const run = reduceAll(approve)

  it('ends succeeded with every node succeeded', () => {
    expect(run.status).toBe('succeeded')
    expect(run.graphId).toBe('demo-vertical')
    expect(Object.values(run.nodes).map((n) => n.status)).toEqual(['succeeded', 'succeeded', 'succeeded', 'succeeded'])
    expect(run.eventCount).toBe(approve.length)
  })

  it('shows the two independent branches running at the same time', () => {
    let state = initialRun()
    let overlapped = false
    for (const e of approve) {
      state = reduce(state, e)
      const active = ['fast', 'flaky'].filter((id) => ['running', 'retrying'].includes(displayStatus(nodeView(state, id))))
      if (active.length === 2) overlapped = true
    }
    expect(overlapped).toBe(true)
  })

  it('retries only the failing node: two attempts, red then green, sibling untouched', () => {
    const flaky = run.nodes.flaky!
    expect(flaky.attempts.map((a) => a.outcome)).toEqual(['rejected', 'accepted'])
    expect(flaky.attempts.map((a) => a.check?.verdict)).toEqual(['red', 'green'])
    expect(flaky.attempts[0]!.check?.reason).toBe('predicate mismatch')
    expect(flaky.attempts[0]!.check?.checkId).toBe('flaky-ready')
    expect(run.nodes.fast!.attempts).toHaveLength(0)
    expect(run.nodes.apply!.attempts).toHaveLength(0)
  })

  it('attributes logs to the attempt that produced them', () => {
    const flaky = run.nodes.flaky!
    expect(flaky.attempts[0]!.log).toContain('{"ready":false}')
    expect(flaky.attempts[1]!.log).toContain('{"ready":true}')
    expect(flaky.log).toContain('false')
    expect(flaky.log).toContain('true')
    expect(run.nodes.fast!.log).toBe('fast branch done')
  })

  it('records attempt timestamps and the feedback linkage from attempt_input (F2.8a)', () => {
    const flaky = run.nodes.flaky!
    const started = approve.filter((e) => e.type === 'attempt_started' && e.node_id === 'flaky')
    const finished = approve.filter((e) => e.type === 'attempt_finished' && e.node_id === 'flaky')
    expect(flaky.attempts.map((a) => a.startedAt)).toEqual(started.map((e) => e.timestamp))
    expect(flaky.attempts.map((a) => a.finishedAt)).toEqual(finished.map((e) => e.timestamp))
    expect(flaky.attempts[0]!.previousAttemptId).toBeUndefined()
    expect(flaky.attempts[1]!.previousAttemptId).toBe(flaky.attempts[0]!.id)
    expect(flaky.attempts[1]!.previousCheckId).toBe('flaky-ready')
    // Shell producers emit no node_evidence: not observed, never an empty list.
    expect(flaky.attempts.map((a) => a.changedFiles)).toEqual([undefined, undefined])
  })

  // roadmap: F2.7 FR5 (node-level evidence is kept on the node, never on an attempt)
  it('attaches node_evidence only to the attempt it names, and keeps it on the node without an attempt ID', () => {
    const [a1, a2] = run.nodes.flaky!.attempts.map((a) => a.id)
    const base = approve.find((e) => e.type === 'attempt_finished' && e.attempt_id === a1)!
    const evidence = (attempt: string | undefined, seq: number): ApEvent => ({ ...base, sequence: seq, type: 'node_evidence', attempt_id: attempt, payload: { adapter_id: 'x', adapter_version: '', changed_files: [{ path: 'b.go', provenance: 'observed' }, { path: 'a.go', provenance: 'observed' }] } })
    let state = reduceAll(approve)
    state = reduce(state, evidence(a2, 1000))
    state = reduce(state, evidence(undefined, 1001))
    expect(state.nodes.flaky!.attempts.map((a) => a.changedFiles)).toEqual([undefined, ['a.go', 'b.go']])
    expect(state.nodes.flaky!.changedFiles).toEqual(['a.go', 'b.go'])
    expect(reduce(reduceAll(approve), evidence(undefined, 1001)).nodes.flaky!.attempts.map((a) => a.changedFiles)).toEqual([undefined, undefined])
  })

  it('records an abandoned executor on its node and as a failed EventLog row (ADR-0044)', () => {
    const base = approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!
    const abandoned: ApEvent = { ...base, sequence: 1000, type: 'executor_abandoned', payload: { reason: 'node_timeout', bound_ms: 7000 } }
    const state = reduce(reduceAll(approve), abandoned)
    expect(state.nodes.fast!.abandoned).toBe('node_timeout')
    expect(state.nodes.flaky!.abandoned).toBeUndefined()
    expect(state.tail[state.tail.length - 1]).toMatchObject({ type: 'executor_abandoned', detail: 'node_timeout', kind: 'failed', node: 'fast' })
  })

  it('records an abandoned executor under an interrupt like one under a timeout (ADR-0061)', () => {
    const base = approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!
    const abandoned: ApEvent = { ...base, sequence: 1000, type: 'executor_abandoned', payload: { reason: 'interrupt', bound_ms: 7000 } }
    const state = reduce(reduceAll(approve), abandoned)
    expect(state.nodes.fast!.abandoned).toBe('interrupt')
    expect(state.tail[state.tail.length - 1]).toMatchObject({ type: 'executor_abandoned', detail: 'interrupt', kind: 'failed', node: 'fast' })
  })

  it('tolerates a schema-18 artifact_recorded event: only a tail row and the schema version change', () => {
    const base = approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!
    const hash = 'ab'.repeat(32)
    const recorded: ApEvent = { ...base, sequence: 1000, event_schema_version: 18, attempt_id: 'att', type: 'artifact_recorded', payload: { artifact_id: `sha256-${hash}`, type: 'log', media_type: 'text/plain; charset=utf-8', size_bytes: 6, sha256: hash, stream: 'stdout', truncated: false, omitted_bytes: 0, redactions_applied: false } }
    const before = reduceAll(approve)
    const after = reduce(before, recorded)
    expect(after.nodes).toEqual(before.nodes)
    expect(after.tail[after.tail.length - 1]).toMatchObject({ type: 'artifact_recorded', node: 'fast' })
  })

  it('derives "retrying" from the second attempt, not from stored state', () => {
    const i = firstIndex(approve, (e) => e.type === 'attempt_started' && e.payload.number === 2)
    const state = reduceAll(approve.slice(0, i + 1))
    expect(displayStatus(nodeView(state, 'flaky'))).toBe('retrying')
    expect(state.nodes.flaky!.status).toBe('running')
  })

  it('keeps a waiting node waiting across run_resumed and forgets the decision time of an abandoned request', () => {
    const asked = firstIndex(approve, (e) => e.type === 'approval_requested')
    const request = approve[asked]!
    const after = (type: string, offset: number, extra: Partial<ApEvent> = {}): ApEvent => ({ ...request, type, sequence: request.sequence + offset, payload: {}, ...extra })
    const waiting = reduceAll(approve.slice(0, asked + 1))
    const resumed = reduce(waiting, after('run_resumed', 1, { node_id: undefined, node_run_id: undefined, payload: { waiting: ['approve'] } }))
    expect(resumed.status).toBe('running')
    expect(pendingApprovals(resumed).map((n) => n.id)).toEqual(['approve'])

    const decided = reduce(resumed, after('approval_decided', 2, { payload: { decision: 'approved' } }))
    const again = reduceAll([after('node_started', 3, { node_run_id: 'retried' }), after('approval_requested', 4, { node_run_id: 'retried', payload: request.payload })], decided)
    expect(again.nodes.approve!.status).toBe('waiting_human')
    expect(again.nodes.approve!.approval?.decision).toBeUndefined()
    expect(again.nodes.approve!.approvalDecidedAt).toBeUndefined()
  })

  it('waits for a human between approval_requested and approval_decided', () => {
    const requested = firstIndex(approve, (e) => e.type === 'approval_requested')
    const waiting = reduceAll(approve.slice(0, requested + 1))
    expect(waiting.nodes.approve!.status).toBe('waiting_human')
    expect(waiting.nodes.approve!.approval?.prompt).toContain('Approve applying')
    expect(waiting.nodes.approve!.approval?.context[0]?.name).toBe('summary')
    expect(pendingApprovals(waiting).map((n) => n.id)).toEqual(['approve'])
    expect(nodeView(waiting, 'apply').status).toBe('pending')
    expect(waiting.status).toBe('running')

    const decided = firstIndex(approve, (e) => e.type === 'approval_decided')
    const after = reduceAll(approve.slice(0, decided + 1))
    expect(after.nodes.approve!.approval?.decision).toBe('approved')
    expect(pendingApprovals(after)).toHaveLength(0)
  })
})

describe('rejected run', () => {
  const run = reduceAll(reject)
  it('fails the human node with a safe code and skips the dependent', () => {
    expect(run.status).toBe('failed')
    expect(run.nodes.approve!.status).toBe('failed')
    expect(run.nodes.approve!.failureKind).toBe('rejected')
    expect(run.nodes.approve!.diagnosticCodes).toContain('human_rejected')
    expect(run.nodes.approve!.approval?.decision).toBe('rejected')
    expect(run.nodes.apply!.status).toBe('skipped')
  })
})

describe('reducer properties', () => {
  it('is idempotent under replay and reconnect (duplicate events are ignored) [F2.5-AC1]', () => {
    const once = reduceAll(approve)
    const twice = reduceAll([...approve, ...approve])
    expect(twice).toEqual(once)
    const half = approve.length >> 1
    const resumed = reduceAll(approve, reduceAll(approve.slice(0, half)))
    expect(resumed).toEqual(once)
  })

  it('gives the same state for a stored replay and an incremental live stream', () => {
    let live = initialRun()
    for (const e of approve) live = reduce(live, e)
    expect(live).toEqual(reduceAll(approve))
  })

  it('never mutates its input state', () => {
    const before = reduceAll(approve.slice(0, 10))
    const snapshot = JSON.stringify(before)
    reduce(before, approve[10]!)
    expect(JSON.stringify(before)).toBe(snapshot)
  })

  it('ignores event types it does not know', () => {
    const unknown = { ...approve[1]!, type: 'future_event', sequence: 9999, payload: { x: 1 } }
    const state = reduce(reduceAll(approve), unknown)
    expect(state.status).toBe('succeeded')
    expect(state.lastSequence).toBe(9999)
  })

  it('reports a log without a terminal event as interrupted unless it is being followed', () => {
    const cut = reduceAll(approve.slice(0, 12))
    expect(cut.status).toBe('running')
    expect(settle(cut, false).status).toBe('interrupted')
    expect(settle(cut, true).status).toBe('running')
    expect(settle(reduceAll(approve), false).status).toBe('succeeded')
  })

  it('bounds retained log text', () => {
    const big = btoa('x'.repeat(40 * 1024))
    const base = approve.find((e) => e.type === 'log_chunk')!
    let state = initialRun()
    for (let i = 1; i <= 4; i++) {
      state = reduce(state, { ...base, sequence: i, payload: { stream: 'stdout', data: big } })
    }
    expect(state.nodes[base.node_id!]!.log.length).toBe(MAX_LOG_CHARS)
  })
})

describe('interrupted runs (F3.2)', () => {
  // The log is cut where nodes are in each unfinished state, as a kill -9 would leave it.
  const cutAfter = (pred: (e: ApEvent) => boolean) => approve.slice(0, firstIndex(approve, pred) + 1)
  const waiting = cutAfter((e) => e.type === 'approval_requested')
  const flakyAttempts = approve.filter((e) => e.type === 'attempt_started' && e.node_id === 'flaky')
  const retrying = approve.slice(0, approve.indexOf(flakyAttempts[1]!) + 1)

  it('derives interrupted nodes once the run is interrupted and leaves finished nodes alone', () => {
    for (const events of [waiting, retrying]) {
      const open = reduceAll(events)
      const settled = settle(open, false)
      expect(settled.status).toBe('interrupted')
      let unfinished = 0
      for (const [id, node] of Object.entries(open.nodes)) {
        const unfinishedNode = node.status === 'running' || node.status === 'waiting_human'
        unfinished += unfinishedNode ? 1 : 0
        expect(settled.nodes[id]!.status).toBe(unfinishedNode ? 'interrupted' : node.status)
        expect(displayStatus(settled.nodes[id]!)).toBe(unfinishedNode ? 'interrupted' : displayStatus(node))
      }
      expect(unfinished).toBeGreaterThan(0)
    }
    expect(displayStatus(reduceAll(waiting).nodes.approve!)).toBe('waiting_human')
    expect(displayStatus(settle(reduceAll(waiting), false).nodes.approve!)).toBe('interrupted')
    expect(displayStatus(reduceAll(retrying).nodes.flaky!)).toBe('retrying')
    expect(displayStatus(settle(reduceAll(retrying), false).nodes.flaky!)).toBe('interrupted')
  })

  it('keeps every node as the events said while the run is still followed', () => {
    const open = reduceAll(waiting)
    expect(settle(open, true)).toBe(open)
  })

  it('does not touch a finished run', () => {
    const finished = reduceAll(approve)
    expect(settle(finished, false)).toBe(finished)
  })

  it('uses the store status for a run live in another process', () => {
    const open = reduceAll(waiting)
    // the stored log ended normally but a writer still holds the run: not interrupted
    expect(presentRun(open, true, false, 'running')).toBe(open)
    expect(presentRun(open, true, false, 'interrupted').status).toBe('interrupted')
    expect(presentRun(open, true, false).status).toBe('interrupted')
  })

  it('reduces the stored sequence and the same sequence delivered as a stream to the same state [F2.5-AC2]', () => {
    const stored = reduceAll(approve)
    // a stream replays what the client already has and delivers in batches
    let streamed = initialRun()
    for (const batch of [approve.slice(0, 7), approve.slice(3, 20), approve.slice(0, approve.length), approve.slice(15)]) {
      streamed = batch.reduce(reduce, streamed)
    }
    expect(streamed).toEqual(stored)
  })
})

describe('lost connection after the run already finished', () => {
  it('is not reported once the terminal event was received', () => {
    expect(streamLost(reduceAll(approve), 'dropped')).toBeNull()
    expect(streamLost(reduceAll(reject), 'dropped')).toBeNull()
  })
  it('is reported while the run is still open', () => {
    expect(streamLost(reduceAll(approve.slice(0, 12)), 'dropped')).toBe('dropped')
    expect(streamLost(reduceAll(approve.slice(0, 12)), null)).toBeNull()
  })
})

describe('stream end classification', () => {
  it('treats only the server end event as a complete run', () => {
    expect(classifyEnd('end')).toEqual({ kind: 'complete' })
  })
  it('reports everything else as a lost connection, never as an interrupted run', () => {
    for (const reason of ['closed', 'aborted', 'http 500', 'fetch failed', '']) {
      expect(classifyEnd(reason).kind).toBe('lost')
    }
    const storage = classifyEnd('server_error')
    expect(storage.kind === 'lost' && storage.message).toMatch(/could not be stored/)
    expect(storage.kind === 'lost' && storage.code).toBe('storage')
    const dropped = classifyEnd('eof')
    expect(dropped.kind === 'lost' && dropped.code).toBe('connection')
  })
  it('does not invent a terminal status when the connection is lost mid-run', () => {
    const cut = reduceAll(approve.slice(0, 12))
    expect(presentRun(cut, false, true).status).toBe('running') // lost: keep what the events said
    expect(presentRun(cut, false, false).status).toBe('running') // still following
    expect(presentRun(cut, true, false).status).toBe('interrupted') // ended normally, no terminal event
    expect(presentRun(reduceAll(approve), true, false).status).toBe('succeeded')
  })
})

// F2.6 FR1: the facts the overview's waits and run identity are computed from.
describe('timestamps and identity kept for the run overview', () => {
  const run = reduceAll(approve)
  const stamp = (type: string, node: string) => approve.find((e) => e.type === type && e.node_id === node)!.timestamp

  it('keeps node_ready, approval_requested and approval_decided timestamps per node', () => {
    expect(run.nodes.fast!.readyAt).toBe(stamp('node_ready', 'fast'))
    expect(run.nodes.approve!.readyAt).toBe(stamp('node_ready', 'approve'))
    expect(run.nodes.approve!.approvalRequestedAt).toBe(stamp('approval_requested', 'approve'))
    expect(run.nodes.approve!.approvalDecidedAt).toBe(stamp('approval_decided', 'approve'))
    expect(run.nodes.fast!.approvalRequestedAt).toBeUndefined()
  })

  it('keeps the run id and the graph version from the events', () => {
    expect(run.runId).toBe(approve[0]!.run_id)
    expect(run.graphVersion).toBe(approve[0]!.graph_version)
    expect(run.graphVersion).toMatch(/^sha256-v0:/)
    expect(initialRun().graphVersion).toBeUndefined()
  })

  it('leaves an unreached timestamp unknown, not empty', () => {
    const waiting = reduceAll(approve.slice(0, firstIndex(approve, (e) => e.type === 'approval_requested') + 1))
    expect(waiting.nodes.approve!.approvalRequestedAt).toBeDefined()
    expect(waiting.nodes.approve!.approvalDecidedAt).toBeUndefined()
    expect(waiting.nodes.apply).toBeUndefined()
  })

  it('is unchanged by a replayed or duplicated delivery', () => {
    const replayed = reduceAll(approve, reduceAll(approve.slice(0, 15)))
    expect(replayed).toEqual(run)
  })
})

describe('usage_recorded (event schema 29, ADR-0107)', () => {
  it('keeps the usage on the node run that reported it and changes nothing else [F3.10a-AC1]', () => {
    const at = firstIndex(approve, (e) => e.type === 'node_finished')
    const finished = approve[at]!
    const usage: ApEvent = { ...finished, event_schema_version: 29, type: 'usage_recorded', payload: { input_tokens: 0, output_tokens: 12 } }
    const before = reduceAll(approve.slice(0, at))
    const after = reduce(before, { ...usage, sequence: before.lastSequence + 1 })
    const node = finished.node_id!
    const [only] = after.nodes[node]!.nodeRuns!
    expect(only!.usage).toMatchObject({ inputTokens: 0, outputTokens: 12 })
    delete only!.usage
    expect(after.nodes).toEqual(before.nodes)
    expect(after.status).toBe(before.status)
    expect(after.tail[after.tail.length - 1]).toMatchObject({ type: 'usage_recorded', node: finished.node_id })
    expect(after.tail[after.tail.length - 1]!.detail).toBeUndefined()
  })

  it('puts usage only on the exact attempt or node run it names [F3.10a-AC3]', () => {
    const events: ApEvent[] = []
    const emit = (type: string, nodeRun: string, attempt: string | undefined, payload: Record<string, unknown>) =>
      events.push({ ...approve[0]!, sequence: events.length + 1, type, node_id: 'work', node_run_id: nodeRun, attempt_id: attempt, payload })
    emit('node_started', 'r1', undefined, {})
    emit('attempt_started', 'r1', 'a1', { number: 1, max_attempts: 2 })
    emit('usage_recorded', 'r1', 'other', { input_tokens: 1 })
    emit('usage_recorded', 'other', undefined, { input_tokens: 2 })
    const node = reduceAll(events).nodes.work!
    expect(node.attempts.map((a) => a.usage)).toEqual([undefined])
    expect(node.nodeRuns!.map((r) => r.usage)).toEqual([undefined])
  })
})
