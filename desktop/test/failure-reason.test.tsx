import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { en } from '../src/i18n/en'
import { failureText } from '../src/inboxRun'
import { steps, verdict } from '../src/inspector/model'
import { OutcomeCard } from '../src/overview'
import { nodeView, reduceAll } from '../src/reducer'
import type { ApEvent, GraphSummary } from '../src/types'
import { stepMarkup } from './inspectorHarness'

// F3.8: a green check never explains a failed node. The secret scan of a node
// with a secret is a green check of the node, next to whatever failed it.

const graph: GraphSummary = { nodes: [{ id: 'plan', type: 'agent', max_attempts: 2 }], edges: [] }
const sentence = en['failure.agentOutputHoldsSecret']
const escaped = sentence.replaceAll("'", '&#x27;')
const scanReason = 'no_secret_in_changed_files'

type Step = [type: string, payload: Record<string, unknown>, attempt?: string]

function run(steps_: Step[]) {
  const all: Step[] = [['run_started', {}], ['node_started', {}], ...steps_, ['run_finished', { status: 'failed' }]]
  return reduceAll(
    all.map(([type, payload, attempt], i) => ({
      schema_version: 24, type, sequence: i + 1, timestamp: '2026-12-30T10:00:00Z', run_id: 'r', graph_id: 'g',
      node_id: type.startsWith('run_') ? undefined : 'plan', node_run_id: type.startsWith('run_') ? undefined : 'n1', attempt_id: attempt, payload,
    })) as unknown as ApEvent[],
  )
}

const check = (checkId: string, verdict_: string, reason: string, attempt?: string): Step => ['gate_check', { check_id: checkId, kind: 'k', verdict: verdict_, reason, evidence: [], scope: { checked_inputs: [] } }, attempt]
const failed = (codes: string[], kind = 'executor'): Step => ['node_finished', { status: 'failed', failure_kind: kind, diagnostic_codes: codes }]
const scan = check('secret_in_workspace', 'green', scanReason)
const attempt = (id: string, number: number): Step => ['attempt_started', { number, max_attempts: 2 }, id]
const ended = (id: string, outcome: string): Step => ['attempt_finished', { outcome }, id]

const refused = run([scan, failed(['agent_output_holds_secret'])])
const refusedInLastAttempt = run([
  attempt('a1', 1), check('tests', 'red', 'command exited 1', 'a1'), ended('a1', 'check_failed'),
  attempt('a2', 2), ended('a2', 'execution_error'), scan, failed(['agent_output_holds_secret']),
])

const verdictOf = (r: typeof refused) => verdict(r, steps(r, graph), false)

describe('a node refused for the secret in its output', () => {
  it.each([['one attempt', refused], ['the last attempt of a loop', refusedInLastAttempt]])('says so in words after %s', (_name, r) => {
    const v = verdictOf(r)
    expect(v.title.key).toBe('ri.verdict.nodeFailed')
    expect(v.why).toEqual({ key: 'failure.agentOutputHoldsSecret', params: {} })
    expect(v.code).toBe('agent_output_holds_secret')
  })
  it('says so in the step detail, the overview and the Inbox', () => {
    expect(stepMarkup(refused, graph, 'plan')).toContain(escaped)
    expect(renderToStaticMarkup(<OutcomeCard run={refused} onOpen={() => undefined} />)).toContain(escaped)
    expect(failureText(nodeView(refusedInLastAttempt, 'plan'))).toEqual({ reason: undefined, sentence: 'failure.agentOutputHoldsSecret', output: '' })
  })
})

describe('other failures', () => {
  it.each([
    ['a red check wins over a diagnostic code', [check('execution_policy', 'red', 'secret_found_in_workspace'), failed(['agent_output_holds_secret'], 'policy_blocked')], 'secret_found_in_workspace'],
    ['a diagnostic code comes before the failure kind', [scan, failed(['E_WORKSPACE_CHECK'])], 'E_WORKSPACE_CHECK'],
    ['the failure kind is left without a code', [scan, failed([])], 'executor'],
  ])('%s', (_name, events, code) => {
    const r = run(events as Step[])
    expect(verdictOf(r)).toMatchObject({ why: { key: 'ri.verdict.reason' }, code })
    expect(stepMarkup(r, graph, 'plan')).toContain(`Failed. ${code}`)
    expect(failureText(nodeView(r, 'plan')).reason).not.toBe(scanReason)
  })
})
