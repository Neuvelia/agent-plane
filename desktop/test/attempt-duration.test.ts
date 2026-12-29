import { describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import resumedEvents from './fixtures/resumed-loop.json'
import { compareModel, defaultPair } from '../src/compare'
import { steps } from '../src/inspector/model'
import { nodeView, reduceAll, type RunView } from '../src/reducer'
import { nodeSegments } from '../src/timelineSegments'
import type { ApEvent } from '../src/types'

// F0.6 (ADR-0093): the time of an attempt is attempt_finished.duration_ms, not
// the wait until its batch recorded it. demo-approve.json was recorded before
// the field existed; "flaky" is its two-attempt Shell loop.

const older = approveEvents as unknown as ApEvent[]
const starts = older.filter((e) => e.type === 'attempt_started' && e.node_id === 'flaky')
const finishes = older.filter((e) => e.type === 'attempt_finished' && e.node_id === 'flaky')
const spans = finishes.map((e, i) => Date.parse(e.timestamp) - Date.parse(starts[i]!.timestamp))

/** The recording with duration_ms added to the attempts of "flaky", in order. */
const withDurations = (...durations: number[]): ApEvent[] =>
  older.map((e) => (finishes.includes(e) ? { ...e, payload: { ...e.payload, duration_ms: durations[finishes.indexOf(e)] } } : e))

/** What the run inspector, Compare and the timeline each say the two attempts took. */
function shown(run: RunView) {
  const n = nodeView(run, 'flaky')
  const pair = defaultPair(n)!
  const compared = compareModel(run, n, pair.from, pair.to, 'shell')!
  const start = Date.parse(run.startedAt!)
  const bars = nodeSegments(run, n, start, Date.parse(run.finishedAt ?? run.lastEventAt!)).filter((s) => s.kind === 'attempt')
  return {
    inspector: steps(run, null).find((s) => s.id === 'flaky')!.attempts.map((a) => a.durationMs),
    compare: [compared.from.attemptMs, compared.to.attemptMs],
    timeline: bars.map((s) => Math.round((s.endSeconds - s.startSeconds) * 1000)),
  }
}

describe('attempt duration', () => {
  it('is the recorded duration_ms, zero included', () => {
    expect(shown(reduceAll(withDurations(1, 0)))).toEqual({ inspector: [1, 0], compare: [1, 0], timeline: [1, 0] })
  })

  it('falls back to the event timestamps for a log without the field', () => {
    expect(spans.some((ms) => ms > 1)).toBe(true) // so the fallback is visible
    expect(shown(reduceAll(older))).toEqual({ inspector: spans, compare: spans, timeline: spans })
  })

  it('is unknown for an attempt a later process closed without recording it', () => {
    const resumed = resumedEvents as unknown as ApEvent[]
    const open = resumed.findIndex((e) => e.type === 'run_resumed')
    const started = resumed.slice(0, open).filter((e) => e.type === 'attempt_started').pop()!
    const closed: ApEvent = { ...started, type: 'attempt_finished', sequence: resumed[open]!.sequence + 1, timestamp: resumed[open]!.timestamp, payload: { outcome: 'cancelled' } }
    const run = reduceAll([...resumed.slice(0, open + 1), closed])
    const attempt = run.nodes.flaky!.attempts.find((a) => a.id === started.attempt_id)!
    expect([attempt.outcome, attempt.durationMs]).toEqual(['cancelled', undefined])
  })
})
