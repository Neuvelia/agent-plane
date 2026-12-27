import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import diffEvents from './fixtures/agent-diff-approval.json'
import resumedEvents from './fixtures/resumed-loop.json'
import approveEvents from './fixtures/demo-approve.json'
import { AttemptCompare } from '../src/AttemptCompare'
import { canCompare, compareModel } from '../src/compare'
import { I18nProvider } from '../src/i18n/context'
import { InspectorBody } from '../src/inspector/Body'
import { defaultSelection, steps, verdict } from '../src/inspector/model'
import { ActivityView } from '../src/nodeDetailView'
import { displayStatus, nodeView, presentRun, reduceAll, type RunView } from '../src/reducer'
import type { ApEvent, GraphSummary } from '../src/types'

// F2.5g over a resumed run (F3.3, ADR-0070): one log, several processes. resumed-loop.json is the
// log of the built CLI for a one-node loop whose shell command killed the runner in attempt 2, twice,
// each time followed by `runs resume --retry flaky`, until the third process succeeded.

const resumed = resumedEvents as unknown as ApEvent[]
const approve = approveEvents as unknown as ApEvent[]
const graph: GraphSummary = { nodes: [{ id: 'flaky', type: 'shell', max_attempts: 3 }], edges: [] }

/** The log up to and including the n-th event (from 1) that matches. */
function until(events: ApEvent[], match: (e: ApEvent) => boolean, nth = 1): ApEvent[] {
  let seen = 0
  const at = events.findIndex((e) => match(e) && ++seen === nth)
  expect(at).toBeGreaterThanOrEqual(0)
  return events.slice(0, at + 1)
}
const is = (type: string, number?: number) => (e: ApEvent) => e.type === type && (number === undefined || e.payload.number === number)
const view = (run: RunView) => {
  const list = steps(run, graph)
  return { step: list[0]!, verdict: verdict(run, list, false), selection: defaultSelection(list) }
}
const states = (run: RunView) => view(run).step.attempts.map((a) => [a.number, a.state])

describe('inspector of a resumed run', () => {
  // roadmap: F2.5g-AC1
  it('stops calling the abandoned attempt and node running at run_resumed', () => {
    const run = reduceAll(until(resumed, is('run_resumed')))
    expect(run.status).toBe('running')
    expect(run.nodes.flaky!.status).toBe('interrupted')
    expect(states(run)).toEqual([[1, 'failed'], [2, 'interrupted']])
    expect(view(run).verdict.title.key).toBe('ri.verdict.starting')
    expect(view(run).selection).toEqual({ kind: 'node', node: 'flaky' })
  })

  it('does not call the restarted node "retrying" before its first new attempt', () => {
    const run = reduceAll(until(resumed, is('node_started'), 2))
    expect(displayStatus(nodeView(run, 'flaky'))).toBe('running')
  })

  // roadmap: F2.5g-AC1
  it('follows attempt 1 of the new node run and pairs no earlier node run with it', () => {
    const run = reduceAll(until(resumed, is('attempt_started', 1), 2))
    const { step, verdict: v, selection } = view(run)
    const live = run.nodes.flaky!.attempts[2]!
    expect(states(run)).toEqual([[1, 'failed'], [2, 'interrupted'], [1, 'running']])
    expect(v.title).toEqual({ key: 'ri.verdict.runningAttempt', params: { node: 'flaky', n: 1, max: 3 } })
    expect(v.why?.key).toBe('ri.verdict.progress')
    expect(v.code).toBeUndefined()
    expect(selection).toEqual({ kind: 'attempt', node: 'flaky', attempt: live.id })
    expect(step.upcoming).toBe(2)
  })

  // roadmap: F2.5g-AC1
  it('pairs attempt 2 of the new node run with its own attempt 1 after a second interruption', () => {
    const run = reduceAll(until(resumed, is('attempt_started', 2), 3))
    const attempts = run.nodes.flaky!.attempts
    expect(states(run)).toEqual([[1, 'failed'], [2, 'interrupted'], [1, 'failed'], [2, 'interrupted'], [1, 'failed'], [2, 'running']])
    expect(view(run).verdict.why).toEqual({ key: 'ri.verdict.previousLeft', params: { n: 1 } })
    expect(view(run).verdict.code).toBe(attempts[4]!.check!.reason)
    expect(view(run).selection).toEqual({ kind: 'attempt', node: 'flaky', attempt: attempts[5]!.id })
  })

  it('keeps the abandoned attempts interrupted when the run succeeds, and when it is never resumed again', () => {
    expect(states(reduceAll(resumed)).filter(([, s]) => s === 'interrupted')).toHaveLength(2)
    const stopped = presentRun(reduceAll(until(resumed, is('attempt_started', 2), 2)), true, false)
    expect(stopped.status).toBe('interrupted')
    expect(states(stopped)).toEqual([[1, 'failed'], [2, 'interrupted'], [1, 'failed'], [2, 'interrupted']])
  })

  it('compares an abandoned attempt as interrupted, not as running', () => {
    const run = reduceAll(until(resumed, is('attempt_started', 1), 2))
    const node = run.nodes.flaky!
    expect(canCompare(node)).toBe(true)
    const model = compareModel(run, node, node.attempts[0]!.id, node.attempts[1]!.id, 'shell')!
    expect(model.to.outcome).toBe('interrupted')
  })

  // The recorded loop is a Shell node, so every attempt borrows a diff the engine recorded for an Agent.
  it('compares attempts of two node runs by their place in the log, not by their number', () => {
    const run = reduceAll(resumed)
    const diff = reduceAll(diffEvents as unknown as ApEvent[]).nodes.work!.attempts[0]!.diff
    expect(diff).toBeDefined()
    const node = { ...run.nodes.flaky!, attempts: run.nodes.flaky!.attempts.map((a) => ({ ...a, diff })) }
    const ids = node.attempts.map((a) => a.id)
    const between = (from: number, to: number) => compareModel(run, node, ids[from]!, ids[to]!, 'agent')!.between.map((b) => ids.indexOf(b.attempt.id))
    const html = (from: number, to: number) =>
      renderToStaticMarkup(
        <I18nProvider>
          <AttemptCompare run={run} node={node} kind="agent" from={ids[from]!} to={ids[to]!} onChange={() => undefined} />
        </I18nProvider>,
      )
    expect(node.attempts.map((a) => a.number)).toEqual([1, 2, 1, 2, 1, 2])
    // Attempt 1 of the first node run and attempt 2 of the second.
    expect(between(0, 3)).toEqual([1, 2])
    expect(between(3, 0)).toEqual([2, 1])
    expect(html(0, 3)).not.toContain('ran right after')
    expect(html(0, 3)).toContain('These attempts are not consecutive')
    // Attempts 1 and 2 of the same node run.
    expect(between(2, 3)).toEqual([])
    expect(html(2, 3)).toContain('Attempt 2 ran right after attempt 1')
  })

  it('shows the live attempt, and no feedback from the abandoned node run', () => {
    const run = reduceAll(until(resumed, is('attempt_started', 1), 2))
    const html = renderToStaticMarkup(
      <I18nProvider>
        <InspectorBody run={run} graph={graph} yaml="" lost={false} />
      </I18nProvider>,
    )
    expect(html).toContain('data-live="true"')
    expect(html).toContain('Attempt 1 of 3')
    expect(html).not.toContain('got this feedback')
    expect(html.match(/data-state="running"/g)).toHaveLength(1)
  })

  it('shows a tool call of the abandoned node run as unfinished while the new one runs', () => {
    const before = until(resumed, is('attempt_started', 2))
    const started = before[before.length - 1]!
    const at = resumed.findIndex((e) => e.type === 'run_resumed')
    const tool: ApEvent = { ...started, sequence: started.sequence + 0.5, type: 'tool_call_started', payload: { call_id: 'c1', name: 'edit', status: 'in_progress' } }
    const run = reduceAll([...before, tool, resumed[at]!])
    const html = renderToStaticMarkup(
      <I18nProvider>
        <ActivityView run={run} node={run.nodes.flaky!} />
      </I18nProvider>,
    )
    expect(html).toContain('· unfinished')
  })

  it('keeps a continued human wait waiting under its node run', () => {
    const asked = until(approve, is('approval_requested'))
    const request = asked[asked.length - 1]!
    const resume: ApEvent = { ...request, type: 'run_resumed', sequence: request.sequence + 1, node_id: undefined, node_run_id: undefined, payload: { runtime_version: 'x', kept: ['fast', 'flaky'], pending: ['apply'], uncertain: [], retried: [], waiting: ['approve'] } }
    const run = reduceAll([...asked, resume])
    expect(run.nodes.approve!.status).toBe('waiting_human')
    expect(run.nodes.approve!.nodeRunId).toBe(request.node_run_id)
    expect(defaultSelection(steps(run, null))).toEqual({ kind: 'node', node: 'approve' })
  })

  it('leaves a run that was never resumed as it was', () => {
    const run = reduceAll(until(resumed, is('attempt_started', 2)))
    expect(states(run)).toEqual([[1, 'failed'], [2, 'running']])
    expect(displayStatus(nodeView(run, 'flaky'))).toBe('retrying')
    expect(view(run).verdict.why).toEqual({ key: 'ri.verdict.previousLeft', params: { n: 1 } })
  })
})
