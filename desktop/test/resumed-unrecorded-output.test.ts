import { describe, expect, it } from 'vitest'
import events from './fixtures/resumed-unrecorded-output.json'
import { stopNode } from '../src/inboxRun'
import { steps, verdict } from '../src/inspector/model'
import { nodeView, pendingApprovals, reduceAll } from '../src/reducer'
import type { ApEvent, GraphSummary } from '../src/types'

// F3.3-Q13. The fixture is the log of the built CLI: a run cut while `ask` waited, whose step `w`
// recorded no value for the graph output that reads it, then `runs resume`.

const graph: GraphSummary = {
  nodes: [{ id: 'w', type: 'shell' }, { id: 'ask', type: 'human' }, { id: 'after', type: 'shell' }],
  edges: [{ from: 'w', to: 'ask' }, { from: 'ask', to: 'after' }],
}

describe('a resume that only finishes the run for a graph output without a value', () => {
  const run = reduceAll(events as unknown as ApEvent[])

  // roadmap: F3.3-AC2
  it('ends the run failed and leaves no step working or waiting', () => {
    expect(run.status).toBe('failed')
    expect(run.failureKind).toBe('graph_output')
    expect(['w', 'ask', 'after'].map((id) => nodeView(run, id).status)).toEqual(['succeeded', 'cancelled', 'skipped'])
    expect(pendingApprovals(run)).toEqual([])
    expect(stopNode(run)).toBeUndefined()
  })

  it('says why the run failed although no step did', () => {
    const v = verdict(run, steps(run, graph), false)
    expect(v.title.key).toBe('ri.verdict.failed')
    expect(v.why?.key).toBe('ri.verdict.graphOutput')
  })
})
