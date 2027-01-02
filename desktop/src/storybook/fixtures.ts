// Story data. Every run shown in a story is a REAL recorded event stream
// (test/fixtures/*.json, recorded with `tarmind run --json`); stories never
// build node/run state by hand. Truncating a stream at an event gives the state
// the engine was in at that moment.
import approve from '../../test/fixtures/demo-approve.json'
import approveValues from '../../test/fixtures/demo-approve-values.json'
import reject from '../../test/fixtures/demo-reject.json'
import exhausted from '../../test/fixtures/exhausted.json'
import standaloneGate from '../../test/fixtures/standalone-gate-red.json'
import demoYaml from '../../../.agents/graphs/demo-vertical.yaml?raw'
import exhaustedYaml from '../../test/fixtures/exhausted.yaml?raw'
import standaloneGateYaml from '../../test/fixtures/standalone-gate-red.yaml?raw'
// Recorded from the engine runtime with the test fake Agent adapter (see the YAML header).
import agentScope from '../../test/fixtures/agent-scope-retry.json'
import agentScopeYaml from '../../test/fixtures/agent-scope-retry.yaml?raw'
// The same Agent unit with attempt diff capture, feeding a human gate (F2.10; see the YAML header).
import agentDiff from '../../test/fixtures/agent-diff-approval.json'
import agentDiffYaml from '../../test/fixtures/agent-diff-approval.yaml?raw'
import agentProgressEvents from '../../test/fixtures/agent-progress.json'
import agentProgressYaml from '../../test/fixtures/agent-progress.yaml?raw'
// Recorded by cmd/tarmind/run_inspector_fixture_test.go: a fake Codex fails a real test script three times, with --record-diffs.
import fixIssue from '../../test/fixtures/fix-issue-failed.json'
import fixIssueYaml from '../../test/fixtures/fix-issue-failed.yaml?raw'
// Recorded from `tarmind serve` with POST /runs/{id}/cancel (ADR-0079; see the YAML header).
import cancelled from '../../test/fixtures/cancelled.json'
import cancelYaml from '../../test/fixtures/cancelled.yaml?raw'
import { pendingApprovals, reduceAll } from '../reducer'
import type { ApEvent, GraphSummary, PendingApproval, RunSummary } from '../types'

export const demoApprove = approve as unknown as ApEvent[]
export const demoReject = reject as unknown as ApEvent[]
export const exhaustedRetries = exhausted as unknown as ApEvent[]
export const standaloneGateRed = standaloneGate as unknown as ApEvent[]
export const standaloneGateGraph: GraphSummary = { nodes: [{ id: 'build', type: 'shell' }, { id: 'accept', type: 'gate' }], edges: [{ from: 'build', to: 'accept' }] }
export { standaloneGateYaml }
export const agentScopeRetry = agentScope as unknown as ApEvent[]
export const agentScopeGraph: GraphSummary = { nodes: [{ id: 'work', type: 'agent', max_attempts: 3 }], edges: [] }
export { agentScopeYaml }
export const agentDiffApproval = agentDiff as unknown as ApEvent[]
export const agentDiffGraph: GraphSummary = { nodes: [{ id: 'work', type: 'agent', max_attempts: 3 }, { id: 'approve', type: 'human' }], edges: [{ from: 'work', to: 'approve' }] }
export { agentDiffYaml }
export const agentProgress = agentProgressEvents as unknown as ApEvent[]
export const agentProgressGraph: GraphSummary = { nodes: [{ id: 'work', type: 'agent' }], edges: [] }
export { agentProgressYaml }
/** F2.5g: the design's "fix-issue" run: read-issue, an Agent loop failing its tests gate 3 of 3 times, review and open-pr never started. */
export const fixIssueFailed = fixIssue as unknown as ApEvent[]
export const fixIssueGraph: GraphSummary = {
  nodes: [
    { id: 'read-issue', type: 'shell' },
    { id: 'implement', type: 'agent', max_attempts: 3 },
    { id: 'review', type: 'human' },
    { id: 'open-pr', type: 'shell' },
  ],
  edges: [
    { from: 'read-issue', to: 'implement' },
    { from: 'implement', to: 'review' },
    { from: 'review', to: 'open-pr' },
  ],
}
export { fixIssueYaml }
// The engine emits progress_omitted only past its 4 MiB / 4096-item retention
// bound (internal/app/trace); the same recording with that marker, in the
// engine's payload shape, placed before run_finished as the collector does.
const progressEnd = agentProgress[agentProgress.length - 1]!
export const agentProgressOmitted: ApEvent[] = [
  ...agentProgress.slice(0, -1),
  { ...progressEnd, type: 'progress_omitted', payload: { retained_events: 12, retained_bytes: 4096, live_events: 3, live_bytes: 512, live_stopped: false } },
  { ...progressEnd, sequence: progressEnd.sequence + 1 },
]
// The same run with attempt 2's check replaced by the payload the engine emits in
// warn mode when Git inspection fails (internal/gate/changed_files.go
// indeterminateChangedFiles): green, but the scope was not determined.
const lastScopeCheck = agentScopeRetry.filter((e) => e.type === 'gate_check')[1]
export const agentScopeIndeterminate: ApEvent[] = agentScopeRetry.map((e) =>
  e === lastScopeCheck
    ? {
        ...e,
        payload: {
          check_result_version: 1,
          scope: { checked_inputs: ['candidate'] },
          duration_ns: 0,
          check_id: 'scope',
          kind: 'changed_files_scope',
          verdict: 'green',
          reason: 'changed_files_scope_indeterminate',
          evidence: [{ kind: 'changed_files_scope', reference: { kind: 'diff', state: 'unavailable', reason: 'git_inspection_failed' }, source: 'git' }],
          changed_files_scope: { mode: 'warn', allowed_paths: ['src/'], scope_redacted: false, baseline_head: 'unavailable', observed_count: 0 },
        },
      }
    : e,
)

// The recorded retry with long identifiers in its reasons, evidence and paths (#232); one has no separator at all.
const longPath = 'src/internal/very_long_package_name/changed_files_scope_test.go'
const unbroken = 'x'.repeat(90)
const longIdentifiers: Partial<Record<string, (p: Record<string, unknown>) => Record<string, unknown>>> = {
  gate_check: (p) => ({
    ...p,
    check_id: 'changed_files_scope_check',
    reason: p.verdict === 'red' ? 'changed_files_outside_scope' : `json_predicate_${unbroken}`,
    evidence: [longPath, unbroken].map((path) => ({ kind: 'changed_files_scope', source: 'json_predicate', path, reference: { kind: 'diff', state: 'unavailable', reason: 'git_inspection_failed' } })),
  }),
  node_evidence: (p) => ({ ...p, changed_files: [longPath, unbroken].map((path) => ({ path, provenance: 'observed' })) }),
  attempt_input: (p) => (p.previous_check_id ? { ...p, previous_check_id: 'changed_files_scope_check' } : p),
}
export const agentScopeLongIdentifiers: ApEvent[] = agentScopeRetry.map((e) => {
  const lengthen = longIdentifiers[e.type]
  return lengthen ? { ...e, payload: lengthen(e.payload) } : e
})

// The summary GET /runs/{id} returns for demo-vertical.yaml, ports and bindings included (F2.7 FR10).
const port = (name: string, type: string) => ({ name, type, required: true })
export const demoGraph: GraphSummary = {
  nodes: [
    { id: 'fast', type: 'shell', inputs: [], outputs: [port('stdout', 'string')] },
    { id: 'flaky', type: 'shell', max_attempts: 3, inputs: [], outputs: [port('json', 'json')] },
    { id: 'approve', type: 'human', inputs: [port('evidence', 'json'), port('summary', 'string')], outputs: [port('decision', 'string')] },
    { id: 'apply', type: 'shell', inputs: [port('decision', 'string')], outputs: [] },
  ],
  edges: [
    { from: 'fast', to: 'approve' },
    { from: 'flaky', to: 'approve' },
    { from: 'approve', to: 'apply' },
  ],
  bindings: [
    { source: { node: 'approve', port: 'decision' }, target: { node: 'apply', input: 'decision' } },
    { source: { node: 'flaky', port: 'json' }, target: { node: 'approve', input: 'evidence' } },
    { source: { node: 'fast', port: 'stdout' }, target: { node: 'approve', input: 'summary' } },
  ],
}
/** The same graph as an older engine reports it: no ports, no bindings. */
export const demoGraphOlderEngine: GraphSummary = { nodes: demoGraph.nodes.map(({ id, type, max_attempts }) => ({ id, type, max_attempts })), edges: demoGraph.edges }
// The demo run with value recording on (event schema 10), and variants of it
// that change one value_recorded payload the way the engine would record it.
export const demoApproveValues = approveValues as unknown as ApEvent[]
const fastValue = demoApproveValues.find((e) => e.type === 'value_recorded' && e.node_id === 'fast')!
const withFastValue = (payload: Record<string, unknown>, extra: ApEvent[] = []): ApEvent[] => [...demoApproveValues.map((e) => (e === fastValue ? { ...e, payload: { ...e.payload, ...payload } } : e)), ...extra]
export const demoValuesNotRecorded = demoApproveValues.filter((e) => e.type !== 'value_recorded')
export const demoValuesTruncatedRedacted = withFastValue({ truncated: true, redacted: true })
const lastValueEvent = demoApproveValues[demoApproveValues.length - 1]!
export const demoValuesAmbiguous = withFastValue({}, [{ ...fastValue, sequence: lastValueEvent.sequence + 1, payload: { ...fastValue.payload, node_run_id: 'another-node-run' } }])
export const exhaustedGraph: GraphSummary = { nodes: [{ id: 'flaky', type: 'shell', max_attempts: 3 }], edges: [] }

export { demoYaml, exhaustedYaml }

/** The stream up to and including the first event matching `pred`. */
export function until(events: ApEvent[], pred: (e: ApEvent) => boolean): ApEvent[] {
  const i = events.findIndex(pred)
  if (i < 0) throw new Error('fixture has no matching event')
  return events.slice(0, i + 1)
}

export const waitingForHuman = until(demoApprove, (e) => e.type === 'approval_requested')
export const agentDiffWaiting = until(agentDiffApproval, (e) => e.type === 'approval_requested')
// Variants of the recorded diff run for Attempt Compare: attempt 1 not recorded, a capture diagnostic on attempt 2, a truncated and redacted file.
const diffAttempt = (n: number) => agentDiffApproval.filter((e) => e.type === 'attempt_started')[n - 1]!.attempt_id
const isDiff = (e: ApEvent, attemptId: string | undefined) => e.type === 'attempt_diff' && e.attempt_id === attemptId
export const agentDiffFirstNotRecorded = agentDiffApproval.filter((e) => !isDiff(e, diffAttempt(1)))
export const agentDiffIncomplete = agentDiffApproval.map((e) => (isDiff(e, diffAttempt(2)) && !e.payload.path ? { ...e, payload: { ...e.payload, diagnostic_code: 'E_DIFF_TIMEOUT' } } : e))
export const agentDiffTruncatedRedacted = agentDiffApproval.map((e) => (isDiff(e, diffAttempt(1)) && e.payload.path === 'src/a.go' ? { ...e, payload: { ...e.payload, truncated: true, redacted: true } } : e))
// The waiting diff run with text a person must still read correctly (F2.10): a direction override
// in the prompt, context, check reason, a file name and a patch, a cut context value, and more
// changed files than are first listed, one of them outside the allowed paths and sorting last.
const RLO = '\u202e'
export const untrustedFiles = [...Array.from({ length: 12 }, (_, i) => `src/f${String(i).padStart(2, '0')}.go`), `src/a${RLO}.txt`, 'tools/deploy.sh']
function withUntrustedText(e: ApEvent): ApEvent {
  if (e.type === 'approval_requested')
    return { ...e, payload: { ...e.payload, prompt: `Apply the change${RLO}?\nsecond line`, context: [{ name: 'plan', value: `ok${RLO}\nrest`, truncated: true }] } }
  if (e.attempt_id !== diffAttempt(2)) return e
  if (e.type === 'node_evidence') return { ...e, payload: { ...e.payload, changed_files: untrustedFiles.map((path) => ({ path })) } }
  if (e.type === 'gate_check') return { ...e, payload: { ...e.payload, reason: `within${RLO}scope`, evidence: [{ kind: 'changed_files_scope', source: 'git', path: 'tools/deploy.sh' }] } }
  if (e.type === 'attempt_diff' && e.payload.path === 'src/b.go') return { ...e, payload: { ...e.payload, path: `src/b${RLO}.go`, patch: `@@ -0,0 +1 @@\n+x${RLO}\n` } }
  return e
}
/** All attempts together: the recorded first attempt adds outside.go (outside too) and src/a.go. */
export const untrustedFileCount = untrustedFiles.length + 2
export const agentDiffUntrustedText = agentDiffWaiting.map(withUntrustedText)
/**
 * demo-vertical with the workspace check the engine records for a step that holds a secret
 * (internal/runtime/secret_scan_check.go): before the end of "fast", with no attempt ID. The
 * verdict is green although the search was not done, or was done in part.
 */
export const withSecretSearch = (events: ApEvent[], reason: string, unavailable: string): ApEvent[] =>
  events
    .flatMap((e) =>
      e.type === 'node_finished' && e.node_id === 'fast'
        ? [
            {
              ...e,
              type: 'gate_check',
              payload: {
                check_result_version: 1,
                scope: { checked_inputs: ['changed_files'] },
                duration_ns: 0,
                check_id: 'secret_in_workspace',
                kind: 'secret_in_workspace',
                verdict: 'green',
                reason,
                evidence: [{ kind: 'secret_in_workspace', source: 'secret_in_workspace', reference: { kind: 'diff', state: 'unavailable', reason: unavailable } }],
              },
            },
            e,
          ]
        : [e],
    )
    .map((e, i) => ({ ...e, sequence: i + 1 }))
export const secretsNotSearched = withSecretSearch(demoApprove, 'secret_scan_unobserved', 'git_evidence_unavailable')
export const secretsSearchedInPart = withSecretSearch(demoApprove, 'secret_scan_incomplete', 'file_too_large')
export const runningParallel = until(demoApprove, (e) => e.type === 'attempt_started' && e.sequence > 6)

export function summaryOf(events: ApEvent[], status: string): RunSummary {
  const first = events[0]!
  const last = events[events.length - 1]!
  const str = (v: unknown) => (typeof v === 'string' && v !== '' ? v : undefined)
  const p = first.payload
  return {
    run_id: first.run_id,
    graph_id: first.graph_id,
    graph_version: first.graph_version,
    started_at: first.timestamp,
    ...(last.type === 'run_finished' ? { finished_at: last.timestamp } : {}),
    repo_name: str(p.repo_name),
    repo_branch: str(p.repo_branch),
    repo_commit: str(p.repo_commit),
    runtime_version: str(p.runtime_version),
    status,
    event_count: events.length,
  }
}

/**
 * Pending approvals as the API would list them, derived from the event stream. `blast_radius` is
 * copied as recorded on approval_requested (the hub stores the same value, F3.9d) and left out when absent.
 */
export function approvalsOf(events: ApEvent[]): PendingApproval[] {
  const run = reduceAll(events)
  const recorded = (nodeRunId: string) => events.find((e) => e.type === 'approval_requested' && e.node_run_id === nodeRunId)?.payload.blast_radius
  return pendingApprovals(run).flatMap((n) => {
    if (!n.approval || !n.nodeRunId || !run.runId) return []
    const blast = recorded(n.nodeRunId)
    return [{ run_id: run.runId, node_id: n.id, node_run_id: n.nodeRunId, prompt: n.approval.prompt, context: n.approval.context, ...(blast === undefined ? {} : { blast_radius: blast }) }]
  })
}

/** The same recorded stream under another run ID, so one story can list two runs of the same recording. */
export function asRun(events: ApEvent[], runId: string): ApEvent[] {
  return events.map((e) => ({ ...e, run_id: runId }))
}

/** The same run while attempt 2 works on the feedback of attempt 1 (up to attempt 2's attempt_input). */
export const fixIssueRunning = until(fixIssueFailed, (e) => e.type === 'attempt_input' && e.sequence > 10)

/** F1.6b: a recorded stream with the tier facts of a ladder set on its attempts, one entry per attempt in order (the recording has no `loop.tiers`). */
export function withTiers(events: ApEvent[], tiers: { tier: number; adapter: string; escalation_reason?: string }[]): ApEvent[] {
  let next = 0
  return events.map((e) => (e.type === 'attempt_started' ? { ...e, payload: { ...e.payload, ...tiers[next++] } } : e))
}
export const fixIssueTiers = withTiers(fixIssueFailed, [{ tier: 1, adapter: 'codex' }, { tier: 1, adapter: 'codex' }, { tier: 2, adapter: 'claude', escalation_reason: 'tier_exhausted' }])
export const fixIssueTiersRunning = withTiers(fixIssueRunning, [{ tier: 1, adapter: 'codex' }, { tier: 2, adapter: 'claude', escalation_reason: 'tier_exhausted' }])

/** F3.10a: a recorded stream with what each attempt reported it used, one entry per attempt in order; an undefined one reported nothing (no adapter reports usage yet). */
export function withUsage(events: ApEvent[], usage: (Record<string, unknown> | undefined)[]): ApEvent[] {
  let next = 0
  const reported = events.flatMap((e): ApEvent[] => {
    const payload = e.type === 'attempt_finished' ? usage[next++] : undefined
    return payload ? [{ ...e, type: 'usage_recorded', payload }, e] : [e]
  })
  return reported.map((e, i) => ({ ...e, sequence: i + 1 }))
}
/** Attempt 1 reported nothing, attempt 2 everything and attempt 3 only its input tokens. */
export const fixIssueUsage = withUsage(fixIssueFailed, [undefined, { input_tokens: 48210, output_tokens: 1904, provider_cost: '0.1732', currency: 'USD' }, { input_tokens: 51377 }])

/** #534: the recorded demo with "fast" ending `waitMs` later. "flaky" shares its first batch, so attempt 1 keeps its own time and is recorded that much later. */
export function withSlowPeer(events: ApEvent[], waitMs: number): ApEvent[] {
  const slow = events.findIndex((e) => e.type === 'node_finished' && e.node_id === 'fast')
  const longer = new Set(['fast', 'flaky', undefined])
  const started = new Map(events.filter((e) => e.type === 'attempt_started').map((e) => [e.attempt_id, Date.parse(e.timestamp)]))
  return events.map((e, i) => {
    if (i < slow) return e
    const at = Date.parse(e.timestamp)
    const payload = { ...e.payload }
    if (e.type === 'attempt_finished') payload.duration_ms = at - started.get(e.attempt_id)!
    if ((e.type === 'node_finished' || e.type === 'run_finished') && longer.has(e.node_id)) payload.duration_ms = Number(payload.duration_ms) + waitMs
    return { ...e, timestamp: new Date(at + waitMs).toISOString(), payload }
  })
}
export const demoBatchWait = withSlowPeer(demoApprove, 5000)

/** ADR-0106: the same run as an engine writes it that records each result at once, so the check and the end of attempt 1 come 5 s before "fast" ends. */
function recordedAtOnce(events: ApEvent[], waitMs: number): ApEvent[] {
  const ended = events.findIndex((e) => e.type === 'node_finished' && e.node_id === 'fast')
  const next = events.findIndex((e, i) => i > ended && e.type === 'attempt_started')
  const own = events.slice(ended + 1, next).map((e) => ({ ...e, timestamp: new Date(Date.parse(e.timestamp) - waitMs).toISOString() }))
  return [...events.slice(0, ended), ...own, events[ended]!, ...events.slice(next)].map((e, i) => ({ ...e, sequence: i + 1 }))
}
export const demoBatchWaitAtOnce = recordedAtOnce(demoBatchWait, 5000)

/** F1.4c: the recorded loop with a baseline_check before attempt 1 (the recording has no `loop.baseline`). A stopping one ends the run there. */
export function withBaseline(events: ApEvent[], payload: Record<string, unknown>): ApEvent[] {
  const at = events.findIndex((e) => e.type === 'attempt_started')
  const first = events[at]!
  const check: ApEvent = { ...first, type: 'baseline_check', attempt_id: undefined, payload }
  const stops = payload.classification !== 'red'
  const after = stops ? events.slice(at).filter((e) => !e.attempt_id) : events.slice(at)
  const failure_kind = payload.classification
  const ending = after.map((e) => (stops && 'failure_kind' in e.payload ? { ...e, payload: { ...e.payload, failure_kind, diagnostic_codes: [] } } : e))
  return [...events.slice(0, at), check, ...ending].map((e, i) => ({ ...e, sequence: i + 1 }))
}
export const fixIssueBaselineRed = withBaseline(fixIssueFailed, { classification: 'red', exit_code: 1 })
export const fixIssueBaselineBroken = withBaseline(fixIssueFailed, { classification: 'check_broken', exit_code: 127, reason: 'check exited 127: sh: t.sh: not found; a check that runs a file the change adds must test for it first' })

// ADR-0079: a Shell step cancelled through the loopback cancel route, cut at three moments.
export const cancelRecorded = cancelled as unknown as ApEvent[]
const cancelAt = cancelRecorded.findIndex((e) => e.type === 'cancel_requested')
/** Running, before anyone asked it to stop. */
export const cancelRunning = cancelRecorded.slice(0, cancelAt)
/** cancel_requested is recorded; run_finished has not arrived (what a refresh reads while it stops). */
export const cancelStopping = cancelRecorded.slice(0, cancelAt + 1)
/** What the engine appends once the request is on disk. */
export const cancelAfter = cancelRecorded.slice(cancelAt)
export const cancelGraph: GraphSummary = { nodes: [{ id: 'quick', type: 'shell' }, { id: 'long', type: 'shell' }], edges: [{ from: 'quick', to: 'long' }] }
export { cancelYaml }

// F3.9d blast radius on a waiting approval request. agentDiffWaiting carries the engine's own
// record: L3 scope_violation on outside.go. Attempt 2 restored that file, and an installed adapter
// observes each attempt against a snapshot taken just before it, so the restore is an observed
// write outside the scope (see the YAML header). The variants below change only that one payload
// field of a recorded stream, to show each level, many reasons and "not computed".

/** The stream with approval_requested's `blast_radius` set to `blast`, or removed when `blast` is undefined. */
export function withBlastRadius(events: ApEvent[], blast: unknown): ApEvent[] {
  return events.map((e) => {
    if (e.type !== 'approval_requested') return e
    const payload = Object.fromEntries(Object.entries(e.payload).filter(([k]) => k !== 'blast_radius'))
    return { ...e, payload: blast === undefined ? payload : { ...payload, blast_radius: blast } }
  })
}
/** The demo recording (schema 9) relabelled as schema 20, so a variant carrying blast_radius stays a valid log shape. */
const demoAtSchema20 = waitingForHuman.map((e) => ({ ...e, event_schema_version: 20 }))
const reason = (code: string, nodeId: string, path?: string) => ({ code, node_id: nodeId, ...(path === undefined ? {} : { path }) })
/** L1: the Agent's in-scope writes stayed in an isolated worktree (a producer reaches L1 only with F3.9 data, T5). */
export const blastL1 = withBlastRadius(agentDiffWaiting, { level: 'L1', reasons: [reason('contained', 'work')] })
/** L2: the demo graph's two Shell producers recorded no changed-file evidence. */
export const blastL2 = withBlastRadius(demoAtSchema20, { level: 'L2', reasons: [reason('facts_missing', 'fast'), reason('facts_missing', 'flaky')] })
/** L3 with reasons of two levels: a secret passed to one Shell step, facts missing on the other. */
export const blastL3Reasons = withBlastRadius(demoAtSchema20, { level: 'L3', reasons: [reason('secret_assigned', 'fast'), reason('facts_missing', 'flaky')] })
/** L3 with permission_declared on a request whose context lists no changes: a level the renderer could not derive (F3.9d-AC4). */
export const blastL3Permission = withBlastRadius(demoAtSchema20, { level: 'L3', reasons: [reason('permission_declared', 'flaky')] })
/** L3 with eight listed scope violations and four more the engine counted but did not list. */
export const blastL3Omitted = withBlastRadius(agentDiffWaiting, {
  level: 'L3',
  reasons: ['outside.go', 'Makefile', 'README.md', 'docs/a.md', 'docs/b.md', 'go.mod', 'go.sum', 'scripts/release.sh'].map((p) => reason('scope_violation', 'work', p)),
  omitted_reasons: 4,
})
/** The recorded schema 20 stream without the field: "not computed". */
export const blastAbsent = withBlastRadius(agentDiffWaiting, undefined)
