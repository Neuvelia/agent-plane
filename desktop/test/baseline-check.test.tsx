import { describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import { stepMarkup } from './inspectorHarness'
import { reduceAll } from '../src/reducer'
import { demoGraph } from '../src/storybook/fixtures'
import type { ApEvent } from '../src/types'

// F1.4c (event schema 23): a loop's baseline_check has no attempt and may end
// the node before attempt 1. The stream is demo-approve.json cut after node
// "flaky" started and continued as such a run.
const approve = approveEvents as unknown as ApEvent[]
const started = approve.find((e) => e.type === 'node_started' && e.node_id === 'flaky')!
const prefix = approve.slice(0, approve.indexOf(started) + 1)
const at = (sequence: number, type: string, payload: Record<string, unknown>, attempt?: string): ApEvent => ({ ...started, sequence, type, payload, attempt_id: attempt })
const reason = 'check exited 127; a check that runs a file the change adds must test for it first'

describe('baseline_check (F1.4c)', () => {
  const stopped = reduceAll([...prefix, at(100, 'baseline_check', { classification: 'check_broken', exit_code: 127, reason }), at(101, 'node_finished', { status: 'failed', failure_kind: 'check_broken', duration_ms: 3 })])

  it('keeps a stopped node without attempts and lists the classification as a failure', () => {
    const flaky = stopped.nodes.flaky!
    expect(flaky.attempts).toEqual([])
    expect(flaky.status).toBe('failed')
    expect(flaky.failureKind).toBe('check_broken')
    expect(stopped.tail.find((row) => row.type === 'baseline_check')).toMatchObject({ detail: 'check_broken', kind: 'failed', node: 'flaky' })
  })

  it('renders the stopped step in both languages', () => {
    for (const locale of ['en', 'pl'] as const) expect(stepMarkup(stopped, demoGraph, 'flaky', locale)).toContain('check_broken')
  })

  it('does not count a red baseline as an attempt or a failure', () => {
    const run = reduceAll([...prefix, at(100, 'baseline_check', { classification: 'red', exit_code: 1 }), at(101, 'attempt_started', { number: 1, max_attempts: 3 }, 'a1')])
    expect(run.nodes.flaky!.attempts.map((a) => a.number)).toEqual([1])
    expect(run.tail.find((row) => row.type === 'baseline_check')).toMatchObject({ detail: 'red' })
    expect(run.tail.find((row) => row.type === 'baseline_check')?.kind).toBeUndefined()
  })
})
