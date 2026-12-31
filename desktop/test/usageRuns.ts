import { reduceAll, type RunView } from '../src/reducer'
import type { ApEvent, GraphSummary } from '../src/types'

// Small event streams for the usage tests (F3.10a).

export const graph: GraphSummary = {
  nodes: [
    { id: 'work', type: 'agent', max_attempts: 3 },
    { id: 'once', type: 'agent' },
  ],
  edges: [],
}

export interface Call {
  /** The usage_recorded payload; absent: the call recorded none. */
  usage?: Record<string, unknown>
  nodeRun?: string
  adapter?: string
}

/** The reduced view of a run in which `node` made these calls: attempts of `work`, node runs of `once`. */
export function run(calls: Call[], node: 'work' | 'once' = 'work'): RunView {
  const events: ApEvent[] = []
  const emit = (type: string, nodeRun: string, attempt: string | undefined, payload: Record<string, unknown>) =>
    events.push({ sequence: events.length + 1, timestamp: '2026-12-01T10:00:00Z', event_schema_version: 29, run_id: 'r', graph_id: 'g', node_id: node, node_run_id: nodeRun, attempt_id: attempt, type, payload } as ApEvent)
  let started = ''
  calls.forEach((c, i) => {
    const nodeRun = c.nodeRun ?? 'r1'
    if (nodeRun !== started) emit('node_started', nodeRun, undefined, {})
    started = nodeRun
    const attempt = node === 'work' ? `a${i + 1}` : undefined
    if (attempt) emit('attempt_started', nodeRun, attempt, { number: i + 1, max_attempts: 3, ...(c.adapter ? { tier: 1, adapter: c.adapter } : {}) })
    if (c.usage) emit('usage_recorded', nodeRun, attempt, c.usage)
  })
  return reduceAll(events)
}
