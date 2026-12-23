import { describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import { stepMarkup } from './inspectorHarness'
import { reduceAll } from '../src/reducer'
import { demoGraph } from '../src/storybook/fixtures'
import type { ApEvent } from '../src/types'

// demo-approve.json: recorded `agentplane run .agents/graphs/demo-vertical.yaml --approve approve --json`.
// The stream is cut after node "fast" started and continued as a run whose
// policy blocked that node (F3.9a T6a): policy_violation, a node-run scoped
// red execution_policy Check Result, then the failed node and run with the
// new failure kind policy_blocked. The desktop has no closed list of failure
// kinds and must reduce and render it like any other (F3.9c renders it).
const approve = approveEvents as unknown as ApEvent[]
const started = approve.find((e) => e.type === 'node_started' && e.node_id === 'fast')!
const prefix = approve.slice(0, approve.indexOf(started) + 1)
const at = (sequence: number, type: string, payload: Record<string, unknown>, node = true): ApEvent => {
  const base = { ...started, sequence, type, payload }
  if (!node) {
    delete (base as Partial<ApEvent>).node_id
    delete (base as Partial<ApEvent>).node_run_id
  }
  return base as ApEvent
}
const blocked: ApEvent[] = [
  ...prefix,
  at(100, 'policy_violation', { permission: 'shell', reason: 'launch_refused', outcome: 'blocked', evidence: [], omitted: 0 }),
  at(101, 'gate_check', {
    check_result_version: 1, check_id: 'execution_policy', kind: 'execution_policy', verdict: 'red', reason: 'launch_refused',
    scope: { checked_inputs: ['shell'] }, duration_ns: 0, evidence: [{ kind: 'execution_policy', source: 'execution_policy' }],
  }),
  at(102, 'node_finished', { status: 'failed', failure_kind: 'policy_blocked', duration_ms: 0 }),
  at(103, 'run_finished', { status: 'failed', duration_ms: 1, failure_kind: 'policy_blocked', node_counts: { succeeded: 0, failed: 1, skipped: 0, cancelled: 0 } }, false),
]

describe('a node blocked by its execution policy (F3.9a T6a)', () => {
  it('reduces the policy_blocked failure kind and the red execution_policy check', () => {
    const run = reduceAll(blocked)
    expect(run.status).toBe('failed')
    expect(run.failureKind).toBe('policy_blocked')
    const fast = run.nodes.fast!
    expect(fast.status).toBe('failed')
    expect(fast.failureKind).toBe('policy_blocked')
    expect(fast.check?.verdict).toBe('red')
    expect(fast.check?.reason).toBe('launch_refused')
  })

  it('renders the blocked step in both languages without a dedicated label', () => {
    for (const locale of ['en', 'pl'] as const) {
      expect(stepMarkup(reduceAll(blocked), demoGraph, 'fast', locale)).toContain('launch_refused')
    }
  })
})
