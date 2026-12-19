import { describe, expect, it } from 'vitest'
import { initialRun, MAX_EVENT_ROWS, reduce, reduceAll } from '../src/reducer'
import type { ApEvent } from '../src/types'

// F2.6: reduceAll clones once and applies in place; it must stay observably identical to
// folding the public reduce (one clone per event) and must never touch its inputs.
const fixtures = import.meta.glob<unknown>('./fixtures/*.json', { eager: true, import: 'default' })
const recorded: [string, ApEvent[]][] = Object.entries(fixtures)
  .filter(([, v]) => Array.isArray(v) && v.length > 0 && (v as ApEvent[]).every((e) => typeof e?.sequence === 'number' && typeof e?.type === 'string'))
  .map(([name, v]) => [name, v as ApEvent[]])

const T0 = Date.parse('2026-01-01T00:00:00Z')
const syn = (sequence: number, type: string, seconds: number, extra: Partial<ApEvent> = {}): ApEvent => ({
  event_schema_version: 11,
  type,
  timestamp: new Date(T0 + seconds * 1000).toISOString(),
  sequence,
  run_id: 'r',
  graph_id: 'g',
  graph_version: 'sha256-v0:0123456789abcdef0123',
  payload: {},
  ...extra,
})

function bigStream(total = 10_000): ApEvent[] {
  const attempts = 40
  const out: ApEvent[] = []
  const push = (type: string, seconds: number, extra: Partial<ApEvent> = {}) => out.push(syn(out.length + 1, type, seconds, extra))
  push('run_started', 0)
  push('node_ready', 0, { node_id: 'loop' })
  push('node_started', 5, { node_id: 'loop', node_run_id: 'loop-run' })
  for (let a = 1; a <= attempts; a++) {
    push('attempt_started', 100 * a, { node_id: 'loop', attempt_id: `a${a}`, payload: { number: a, max_attempts: attempts } })
    push('log_chunk', 100 * a + 1, { node_id: 'loop', attempt_id: `a${a}`, payload: { data: btoa(`line ${a}\n`) } })
    push('attempt_finished', 100 * a + 60, { node_id: 'loop', attempt_id: `a${a}`, payload: { outcome: a === attempts ? 'accepted' : 'rejected' } })
  }
  for (let i = 0; out.length < total - 2; i++) push('gate_check', 100 * attempts + 70 + (i % 5), { node_id: 'loop', payload: { verdict: 'red' } })
  push('node_finished', 100 * attempts + 80, { node_id: 'loop', payload: { status: 'succeeded', duration_ms: 1 } })
  push('run_finished', 100 * attempts + 80, { payload: { status: 'succeeded' } })
  return out
}

function deepFreeze<T>(value: T): T {
  if (value && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.freeze(value)
    for (const child of Object.values(value)) deepFreeze(child)
  }
  return value
}

// The reference fold clones per event (quadratic), so it only runs on small streams.
const oracleStreams: [string, ApEvent[]][] = [...recorded, ['synthetic 1,000-event stream', bigStream(1_000)]]
const big = bigStream()
const noMutationStreams: [string, ApEvent[]][] = [...oracleStreams, ['synthetic 10,000-event stream', big]]

describe('reduceAll', () => {
  it('finds the recorded fixtures', () => {
    expect(recorded.length).toBeGreaterThanOrEqual(4)
  })

  for (const [name, events] of oracleStreams) {
    it(`equals folding reduce event by event: ${name}`, () => {
      expect(reduceAll(events)).toEqual(events.reduce(reduce, initialRun()))
    })
  }

  for (const [name, events] of noMutationStreams) {
    it(`does not mutate its starting state or the events: ${name}`, () => {
      const half = Math.floor(events.length / 2)
      const from = deepFreeze(reduceAll(events.slice(0, half)))
      const frozen = deepFreeze(structuredClone(events))
      const result = reduceAll(frozen, from)
      expect(result).toEqual(reduceAll(events))
      expect(result).not.toBe(from)
      expect(from.eventCount).toBe(half)
    })
  }

  it('keeps the bounds on the 10,000-event stream', () => {
    const run = reduceAll(big)
    expect(run.eventCount).toBe(10_000)
    expect(run.tail).toHaveLength(MAX_EVENT_ROWS)
  })

  it('ignores events that are not newer than the starting state', () => {
    const events = recorded[0]![1]
    const once = reduceAll(events)
    expect(reduceAll(events, once)).toBe(once)
    expect(reduceAll([], once)).toBe(once)
  })
})
