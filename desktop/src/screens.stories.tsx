import { allAvailable } from './storybook/capabilityFixtures'
import type { Meta, StoryObj } from '@storybook/react-vite'
import App from './App'
import { AttemptCompare } from './AttemptCompare'
import { defaultPair } from './compare'
import { nodeView, reduceAll } from './reducer'
import { overflowing } from './storybook/overflow'
import { markWelcomeDone } from './capabilities'
import type { BridgeData, BridgeRun, CancelStory, StreamEnding } from './storybook/bridge'
import { cancelAfter, cancelGraph, cancelRecorded, cancelRunning, cancelStopping, cancelYaml, agentDiffFirstNotRecorded, agentDiffGraph, agentDiffIncomplete, agentDiffApproval, agentDiffTruncatedRedacted, agentDiffUntrustedText, agentDiffWaiting, agentDiffYaml, demoApproveValues, demoGraphOlderEngine, demoValuesAmbiguous, demoValuesNotRecorded, demoValuesTruncatedRedacted, agentProgressGraph, agentProgressOmitted, agentProgressYaml, agentScopeGraph, asRun, agentScopeIndeterminate, agentScopeLongIdentifiers, agentScopeRetry, agentScopeYaml, approvalsOf, demoApprove, demoBatchWaitAtOnce, fixIssueFailed, fixIssueGraph, fixIssueRunning, fixIssueTiers, fixIssueTiersRunning, fixIssueUsage, fixIssueBaselineBroken, fixIssueBaselineRed, fixIssueYaml, demoGraph, demoReject, demoYaml, exhaustedGraph, exhaustedRetries, exhaustedYaml, runningParallel, secretsNotSearched, secretsSearchedInPart, standaloneGateGraph, standaloneGateRed, standaloneGateYaml, summaryOf, untrustedFileCount, waitingForHuman } from './storybook/fixtures'
import { Inbox } from './inboxView'
import { Approvals, RunsList } from './views'
import { RunInspector } from './inspector/RunInspector'
import { Sidebar, type NavEntry } from './ui/shell'
import type { ReactNode } from 'react'
import type { ApEvent, GraphSummary, RunArtifact } from './types'

const meta: Meta = { title: 'Screens' }

// The whole app as a returning user sees it: the first-run welcome was already left (recorded in
// `beforeEach`, not during render), so it opens on the Inbox.
const returning = () => {
  markWelcomeDone()
}
function ReturningUser() {
  return (
    <div style={{ height: '100vh', flex: 1 }}>
      <App />
    </div>
  )
}
export default meta
type S = StoryObj

function run(events: ApEvent[], status: string, ending: StreamEnding, demo = true): BridgeRun {
  return { summary: summaryOf(events, status), graph: demo ? demoGraph : exhaustedGraph, yaml: demo ? demoYaml : exhaustedYaml, events, ending }
}
const rid = (events: ApEvent[]) => events[0]!.run_id
const noop = () => undefined

// The run inspector (F2.5g) is full-bleed in the app, beside the sidebar; the stories draw that frame.
function Frame({ children }: { children: ReactNode }) {
  const entries: NavEntry[] = [
    { id: 'inbox', icon: 'home', label: 'nav.inbox' },
    { id: 'runs', icon: 'runs', label: 'nav.runs', active: true },
    { id: 'approvals', icon: 'approvals', label: 'nav.approvals' },
    { id: 'editor', icon: 'editor', label: 'nav.editor' },
  ]
  return (
    <div className="app bleed-run" style={{ flex: 1, minHeight: 0 }}>
      <Sidebar title="Runs" primary={{ id: 'new', icon: 'new', label: 'nav.new' }} entries={entries} deferred={[]} footer={[{ id: 'settings', icon: 'settings', label: 'nav.settings' }]} />
      <div className="col">
        <main id="content" tabIndex={-1}>
          {children}
        </main>
      </div>
    </div>
  )
}
const inspectorOf = (bridgeRun: BridgeRun, theme?: 'light' | 'dark'): S => ({
  parameters: { bridge: { runs: [bridgeRun] } satisfies BridgeData, bleed: true, ...(theme ? { theme } : {}) },
  render: () => (
    <Frame>
      <RunInspector runId={rid(bridgeRun.events)} onBack={noop} onRunAgain={noop} onOpenEditor={noop} onOpenSettings={noop} />
    </Frame>
  ),
})
const inspector = (events: ApEvent[], status: string, ending: StreamEnding, demo = true): S => inspectorOf(run(events, status, ending, demo))
const recorded = (events: ApEvent[], status: string, graph: GraphSummary, yaml: string, ending: StreamEnding = 'end'): BridgeRun => ({ summary: summaryOf(events, status), graph, yaml, events, ending })

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms))
async function untilSelector(root: Element, selector: string): Promise<Element> {
  for (let i = 0; i < 60; i++) {
    const el = root.querySelector(selector)
    if (el) return el
    await wait(50)
  }
  throw new Error(`story never showed ${selector}`)
}
const clickTestId = (id: string): S['play'] => async ({ canvasElement }) => {
  ;((await untilSelector(canvasElement, `[data-testid="${id}"]`)) as HTMLElement).click()
  await wait(150)
}
/** Selects a step of the timeline ("What happened"). */
const openStep = (node: string, tab?: string): S['play'] => async (ctx) => {
  ;((await untilSelector(ctx.canvasElement, `[data-testid="ri-step-${node}"] > button`)) as HTMLElement).click()
  await wait(150)
  if (tab) await clickTestId(tab)!(ctx)
}
const openAttempt = (n: number, tab?: string): S['play'] => async (ctx) => {
  await clickTestId(`ri-attempt-${n}`)!(ctx)
  if (tab) await clickTestId(tab)!(ctx)
}
const openOverview = (then?: string): S['play'] => async (ctx) => {
  await clickTestId('ri-overview')!(ctx)
  if (then) await clickTestId(then)!(ctx)
}
const expectText = async (root: Element, selector: string, text: RegExp) => {
  await untilSelector(root, selector)
  // The verdict re-mounts as events arrive: read the element afresh each time.
  const read = () => root.querySelector(selector)?.textContent ?? ''
  for (let i = 0; i < 60 && !text.test(read()); i++) await wait(50)
  if (!text.test(read())) throw new Error(`${selector} says "${read()}", want ${text}`)
}

// F2.5g, canvas "Run inspector, revised": the recorded fix-issue run, failed (light and dark) and running.
const fixIssue = recorded(fixIssueFailed, 'failed', fixIssueGraph, fixIssueYaml)
export const InspectorRevisedFailed: S = {
  ...inspectorOf(fixIssue),
  play: async ({ canvasElement }) => {
    await expectText(canvasElement, '[data-testid="run-status"]', /implement/)
    await untilSelector(canvasElement, '[data-testid="ri-stop"]')
    await untilSelector(canvasElement, '[data-testid="ri-patch"]')
  },
}
export const InspectorRevisedFailedLight: S = { ...inspectorOf(fixIssue, 'light'), play: InspectorRevisedFailed.play }
const fixIssueLive = recorded(fixIssueRunning, 'running', fixIssueGraph, fixIssueYaml, 'open')
export const InspectorRevisedRunning: S = {
  ...inspectorOf(fixIssueLive),
  play: async ({ canvasElement }) => {
    await untilSelector(canvasElement, '[data-testid="attempt"][data-live="true"]')
    await untilSelector(canvasElement, '[data-testid="ri-attempt-upcoming"]')
  },
}
export const InspectorRevisedRunningLight: S = { ...inspectorOf(fixIssueLive, 'light'), play: InspectorRevisedRunning.play }
export const InspectorRevisedFirstAttempt: S = { ...inspectorOf(fixIssue), play: openAttempt(1) }
export const InspectorRevisedAttemptLog: S = { ...inspectorOf(fixIssue), play: openAttempt(3, 'tab-log') }
// F1.6b: the same run on a tier ladder; attempt 3 (or the live attempt 2) moved to the second tier.
export const InspectorAttemptTiers: S = {
  ...inspectorOf(recorded(fixIssueTiers, 'failed', fixIssueGraph, fixIssueYaml)),
  play: async ({ canvasElement }) => void (await untilSelector(canvasElement, '[data-testid="ri-tier"]')),
}
export const InspectorAttemptTiersRunning: S = {
  ...inspectorOf(recorded(fixIssueTiersRunning, 'running', fixIssueGraph, fixIssueYaml, 'open')),
  play: async ({ canvasElement }) => void (await untilSelector(canvasElement, '[data-live="true"] [data-testid="ri-tier"]')),
}
// F3.10a: attempt 3 reported only its input tokens; attempt 1 reported nothing, so it has no Usage section.
const fixIssueWithUsage = recorded(fixIssueUsage, 'failed', fixIssueGraph, fixIssueYaml)
export const InspectorUsagePartlyReported: S = {
  ...inspectorOf(fixIssueWithUsage),
  play: async ({ canvasElement }) => {
    await expectText(canvasElement, '[data-testid="ri-usage"] [data-testid="usage-input"]', /51,377/)
    await expectText(canvasElement, '[data-testid="ri-usage"] [data-testid="usage-output"]', /unknown/)
  },
}
export const InspectorUsageNotReported: S = {
  ...inspectorOf(fixIssueWithUsage),
  play: async (ctx) => {
    await openAttempt(1)!(ctx)
    await expectText(ctx.canvasElement, '[data-testid="ri-told"]', /attempt 2/)
    if (ctx.canvasElement.querySelector('[data-testid="ri-usage"]')) throw new Error('an attempt that reported nothing has a Usage section')
  },
}
// F1.4c: the check before attempt 1, as it stopped the step and as it let the loop run.
const openImplement: S['play'] = async ({ canvasElement }) => {
  const row = await untilSelector(canvasElement, '[data-testid="ri-step-implement"] > button')
  ;(row as HTMLButtonElement).click()
  await untilSelector(canvasElement, '[data-testid="ri-baseline"]')
}
export const InspectorBaselineBroken: S = { ...inspectorOf(recorded(fixIssueBaselineBroken, 'failed', fixIssueGraph, fixIssueYaml)), play: openImplement }
export const InspectorBaselineRed: S = { ...inspectorOf(recorded(fixIssueBaselineRed, 'failed', fixIssueGraph, fixIssueYaml)), play: openImplement }
// F3.5: the full Shell log of a stored run, one stdout log available and one stderr log deleted (missing).
const fullLogId = (n: string) => `sha256-${n.repeat(64)}`
const fullLogOf = (over: Partial<RunArtifact>): RunArtifact => ({
  artifact_id: fullLogId('1'), type: 'log', media_type: 'text/plain; charset=utf-8', size_bytes: 3145728, sha256: '1'.repeat(64), stream: 'stdout', truncated: false, omitted_bytes: 0,
  redactions_applied: true, node_id: 'read-issue', node_run_id: '', attempt_id: '', sequence: 7, state: 'available', ...over,
})
const fullLogRun: BridgeRun = {
  ...fixIssue,
  artifacts: [fullLogOf({}), fullLogOf({ artifact_id: fullLogId('2'), sha256: '2'.repeat(64), stream: 'stderr', size_bytes: 120, sequence: 8, state: 'missing' })],
  artifactReads: { [fullLogId('1')]: { state: 'available', status: 206, text: '#142 Range parser drops an open upper bound\n'.repeat(40), shownBytes: 1048576, sizeBytes: 3145728, truncated: true } },
}
export const InspectorFullShellLog: S = {
  ...inspectorOf(fullLogRun),
  play: async (ctx) => {
    await openStep('read-issue', 'tab-log')!(ctx)
    await clickTestId('full-log-open')!(ctx)
  },
}
export const InspectorRevisedNotStarted: S = { ...inspectorOf(fixIssue), play: openStep('review') }
export const InspectorRevisedSucceededStep: S = { ...inspectorOf(fixIssue), play: openStep('read-issue') }
export const InspectorRevisedCompare: S = { ...inspectorOf(fixIssue), play: openAttempt(3, 'tab-compare') }

export const InspectorRunning: S = inspector(runningParallel, 'running', 'open')
export const InspectorWaitingForHuman: S = inspector(waitingForHuman, 'running', 'open')
export const InspectorSucceeded: S = inspector(demoApprove, 'succeeded', 'end')
export const InspectorYamlView: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openOverview('view-yaml') }
export const InspectorSplitView: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openOverview('view-split') }
export const InspectorFirstAttempt: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openAttempt(1) }
// F2.8a: compare two attempts of a loop node, from recorded events only.
export const InspectorCompareShellAttempts: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openAttempt(2, 'tab-compare') }
const agentScope = recorded(agentScopeRetry, 'succeeded', agentScopeGraph, agentScopeYaml)
export const InspectorCompareAgentScope: S = { ...inspectorOf(agentScope), play: openAttempt(2, 'tab-compare') }
// Attempt 2's scope check could not inspect Git (warn mode): shown as undetermined, not clean.
export const InspectorCompareScopeIndeterminate: S = { ...inspectorOf(recorded(agentScopeIndeterminate, 'succeeded', agentScopeGraph, agentScopeYaml)), play: openAttempt(2, 'tab-compare') }
// #232: at the panel's narrow width identifiers wrap after `_`, `.` and `/`, each select has its own row and nothing overflows.
const longRun = reduceAll(agentScopeLongIdentifiers)
const longNode = nodeView(longRun, 'work')
const longPair = defaultPair(longNode)!
export const CompareNarrowLongIdentifiers: S = {
  render: () => (
    <div className="ri" style={{ width: 400 }} data-testid="narrow-panel">
      <AttemptCompare run={longRun} node={longNode} kind="agent" from={longPair.from} to={longPair.to} onChange={noop} />
    </div>
  ),
  play: async ({ canvasElement }) => {
    const panel = await waitFor(canvasElement, '[data-testid="narrow-panel"]')
    check(overflowing(panel).length === 0, `nothing is wider than the panel: ${overflowing(panel).join(', ')}`)
    check([...panel.querySelectorAll('wbr')].every((w) => !/flex|grid/.test(getComputedStyle(w.parentElement!).display)), 'an identifier is one run of text, not separate boxes')
    check([...panel.querySelectorAll('select')].every((s) => s.offsetWidth === 400), 'each select takes the full row')
  },
}
// F2.8b: Attempt Compare shows each attempt's recorded diff; one without a recording says so, and a capture problem is said.
const compareDiff = (events: ApEvent[], recordedFiles: number): S => ({
  ...inspectorOf(recorded(events, 'succeeded', agentDiffGraph, agentDiffYaml)),
  play: async (ctx) => {
    await openAttempt(2, 'tab-compare')!(ctx)
    const panel = await waitFor(ctx.canvasElement, '[data-testid="cmp-diff"]')
    check(panel.querySelectorAll('[data-testid="cmp-diff-row"] [data-testid="diff-file"]').length === recordedFiles, 'each recorded file of each attempt is listed under its path')
  },
})
export const InspectorCompareRecordedDiff: S = compareDiff(agentDiffApproval, 5)
export const InspectorCompareDiffNotRecorded: S = compareDiff(agentDiffFirstNotRecorded, 3)
export const InspectorCompareDiffIncomplete: S = compareDiff(agentDiffIncomplete, 5)
export const InspectorCompareDiffTruncatedRedacted: S = compareDiff(agentDiffTruncatedRedacted, 5)
// A standalone Gate has no attempts: its red verdict, reason and evidence show in the step detail.
export const InspectorStandaloneGateRed: S = { ...inspectorOf(recorded(standaloneGateRed, 'failed', standaloneGateGraph, standaloneGateYaml)), play: openStep('accept') }
// F3.8 (ADR-0029, "secrets on Windows", S5): a secret search that was not done, or done in part, has no success mark.
export const InspectorSecretsNotSearched: S = { ...inspector(secretsNotSearched, 'succeeded', 'end'), play: openStep('fast') }
export const InspectorSecretsSearchedInPart: S = { ...inspector(secretsSearchedInPart, 'succeeded', 'end'), play: openStep('fast') }
// F2.7: detail of a non-loop Agent node: facts, observed and reported files, and its activity.
const progress = recorded(agentProgressOmitted, 'succeeded', agentProgressGraph, agentProgressYaml)
export const InspectorAgentNodeDetail: S = { ...inspectorOf(progress), play: openStep('work', 'tab-facts') }
export const InspectorAgentActivity: S = { ...inspectorOf(progress), play: openStep('work', 'tab-activity') }
// F2.7: a node with no progress events and no changed-file evidence says so.
export const InspectorShellNoEvidence: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openStep('fast', 'tab-facts') }
// F2.7: attempt input summary and changed_files_scope policy of a retried Agent unit.
export const InspectorAgentScopeAttempt: S = { ...inspectorOf(agentScope), play: openAttempt(1, 'tab-facts') }
// F2.7 section D: the Data tab of a step, from the run's recorded values.
const dataRun = (events: ApEvent[], graph = demoGraph, node = 'approve'): S => ({ ...inspectorOf(recorded(events, 'succeeded', graph, demoYaml)), play: openStep(node, 'tab-data') })
export const InspectorDataValues: S = dataRun(demoApproveValues)
export const InspectorDataNotRecorded: S = dataRun(demoValuesNotRecorded)
export const InspectorDataOlderRun: S = dataRun(demoApprove)
export const InspectorDataTruncatedRedacted: S = dataRun(demoValuesTruncatedRedacted, demoGraph, 'fast')
export const InspectorDataAmbiguous: S = dataRun(demoValuesAmbiguous, demoGraph, 'fast')
export const InspectorDataBindingsUnavailable: S = dataRun(demoApproveValues, demoGraphOlderEngine)
export const InspectorRejectedByHuman: S = inspector(demoReject, 'failed', 'end')
// F2.10: the waiting human gate shows its reason and the checks and changed files of the nodes it depends on.
export const InspectorWaitingForHumanContext: S = { ...inspector(waitingForHuman, 'running', 'open'), play: openStep('approve') }
// roadmap: F2.10-AC3 (rendered): the gate shows the recorded diff of the attempt it approves, opened file by file.
const diffRun = recorded(agentDiffWaiting, 'running', agentDiffGraph, agentDiffYaml, 'open')
export const InspectorWaitingForHumanDiff: S = {
  ...inspectorOf(diffRun),
  play: async (ctx) => {
    await openStep('approve')!(ctx)
    const files = await waitFor(ctx.canvasElement, '[data-testid="approval-diff"] [data-testid="diff-files"]')
    check(files.querySelectorAll('[data-testid="diff-file"]').length === 3, 'the approved attempt lists three changed files')
    files.querySelector<HTMLElement>('[data-testid="diff-file"] summary')?.click()
    await until(() => !!files.querySelector('details[open] [data-testid="diff-patch"]'), 'opening a file shows its patch')
  },
}
export const InspectorFailedAfterRetries: S = inspector(exhaustedRetries, 'failed', 'end', false)
export const InspectorConnectionLost: S = inspector(waitingForHuman, 'running', 'lost')
export const InspectorFailedEvents: S = { ...inspector(demoReject, 'failed', 'end'), play: openOverview('events-failed') }
// F2.6: node filters, critical path, waits and "what failed", from recorded streams (in "Graph, timeline and events").
export const InspectorFilterRetried: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openOverview('nodes-retried') }
export const InspectorFilterHuman: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openOverview('nodes-human') }
export const InspectorFilterSlow: S = { ...inspector(demoApprove, 'succeeded', 'end'), play: openOverview('nodes-slow') }
export const InspectorFilterFailed: S = { ...inspector(demoReject, 'failed', 'end'), play: openOverview('nodes-failed') }
// Too few finished nodes: Slow is disabled and says why.
export const InspectorSlowUnavailable: S = { ...inspector(runningParallel, 'running', 'open'), play: openOverview() }
// #534, ADR-0106: attempt 1 of "flaky" is recorded at its end, and attempt 2 starts 5 s later because "fast" ran that long; the timeline shows a wait, not a running step.
export const InspectorBatchWait: S = { ...inspector(demoBatchWaitAtOnce, 'succeeded', 'end'), play: openOverview() }
// ADR-0079: Stop run on a running run, over the recorded cancel (test/fixtures/cancelled.yaml).
const cancelRun = (events: ApEvent[], cancel?: CancelStory): BridgeRun => ({ ...recorded(events, 'running', cancelGraph, cancelYaml, 'open'), cancel })
/** Stop run…, once the recorded events show the long step running; then the confirmation. */
const askStop: S['play'] = async ({ canvasElement }) => {
  await untilSelector(canvasElement, '[data-testid="ri-step-long"][data-status="running"]')
  ;((await untilSelector(canvasElement, '[data-testid="run-stop"]')) as HTMLElement).click()
  await untilSelector(canvasElement, '[data-testid="run-stop-confirm"]')
}
const stopRun = (until: string): S['play'] => async (ctx) => {
  await askStop(ctx)
  ;(ctx.canvasElement.querySelector('[data-testid="run-stop-confirm"]') as HTMLElement).click()
  await untilSelector(ctx.canvasElement, until)
}
export const InspectorCancelOffered: S = inspectorOf(cancelRun(cancelRunning))
export const InspectorCancelConfirm: S = { ...inspectorOf(cancelRun(cancelRunning)), play: askStop }
export const InspectorCancelSending: S = { ...inspectorOf(cancelRun(cancelRunning, { hang: true })), play: stopRun('[data-testid="run-cancel"][data-state="sending"]') }
export const InspectorCancelRequested: S = { ...inspectorOf(cancelRun(cancelRunning, { after: [] })), play: stopRun('[data-testid="run-cancel"][data-state="pending"]') }
export const InspectorCancelStoppingAfterRefresh: S = inspectorOf(cancelRun(cancelStopping))
export const InspectorCancelEndsCancelled: S = { ...inspectorOf(cancelRun(cancelRunning, { after: cancelAfter })), play: stopRun('[data-testid="run-status"][data-run-status="cancelled"]') }
export const InspectorCancelled: S = inspectorOf(recorded(cancelRecorded, 'cancelled', cancelGraph, cancelYaml))
export const InspectorCancelNotRecorded: S = {
  ...inspectorOf(cancelRun(cancelRunning, { status: 500, body: { error: { code: 'cancel_not_recorded', message: 'the cancel request could not be recorded; the run was not cancelled by it' } } })),
  play: stopRun('[data-testid="run-cancel-problem"][data-outcome="not_recorded"]'),
}
export const InspectorCancelRunFinished: S = {
  ...inspectorOf(cancelRun(cancelRunning, { status: 409, body: { error: { code: 'run_finished', message: 'the run has already finished' }, run: { id: rid(cancelRunning), status: 'succeeded', reason: '' } } })),
  play: stopRun('[data-testid="run-cancel-problem"][data-outcome="finished"]'),
}
export const InspectorCancelNotActive: S = {
  ...inspectorOf(cancelRun(cancelRunning, { status: 409, body: { error: { code: 'run_not_active', message: 'this run is not executed by this server' }, run: { id: rid(cancelRunning), status: 'running' } } })),
  play: stopRun('[data-testid="run-cancel-problem"][data-outcome="not_active"]'),
}
export const InspectorRunNotFound: S = {
  parameters: { bridge: { runs: [] } satisfies BridgeData, bleed: true },
  render: () => (
    <Frame>
      <RunInspector runId="missing" onBack={noop} />
    </Frame>
  ),
}

export const RunsListEmpty: S = { parameters: { bridge: { runs: [] } }, render: () => <RunsList onOpen={noop} /> }
const withSource = (r: BridgeRun, repo_name: string, repo_branch: string | undefined, repo_commit: string): BridgeRun => ({
  ...r,
  summary: { ...r.summary, repo_name, repo_branch, repo_commit, runtime_version: '0.0.0-dev' },
})
export const RunsListBusy: S = {
  parameters: {
    bridge: {
      runs: [
        withSource(run(runningParallel, 'running', 'open'), 'tarmind', 'main', '1a2b3c4d5e6f7a8b9c0d'),
        withSource(run(demoReject, 'failed', 'end'), 'tarmind', undefined, '9f8e7d6c5b4a39281706'),
        run(exhaustedRetries, 'failed', 'end', false),
      ],
    } satisfies BridgeData,
  },
  render: () => <RunsList onOpen={noop} />,
}

const pending = approvalsOf(waitingForHuman)
export const ApprovalsEmpty: S = { parameters: { bridge: { runs: [] } }, render: () => <Approvals onOpen={noop} /> }
export const ApprovalsOnePending: S = {
  parameters: { bridge: { runs: [run(waitingForHuman, 'running', 'open')], approvals: pending } satisfies BridgeData },
  render: () => <Approvals onOpen={noop} />,
}
export const ApprovalsManyPending: S = {
  parameters: {
    bridge: { runs: [run(waitingForHuman, 'running', 'open')], approvals: [0, 1, 2].flatMap((i) => pending.map((a) => ({ ...a, node_run_id: `${a.node_run_id}-${i}` }))) } satisfies BridgeData,
  },
  render: () => <Approvals onOpen={noop} />,
}
export const ApprovalsDecisionError: S = {
  parameters: { bridge: { runs: [], approvals: pending, decisionFailure: { status: 500, message: 'request failed (500)' } } satisfies BridgeData },
  render: () => <Approvals onOpen={noop} />,
  play: async ({ canvasElement }) => {
    const approve = [...canvasElement.querySelectorAll('button')].find((b) => b.textContent === 'Approve')
    approve?.click()
    await new Promise((r) => setTimeout(r, 50))
  },
}

export const FullAppShell: S = {
  parameters: { bridge: { runs: [run(waitingForHuman, 'running', 'open'), run(exhaustedRetries, 'failed', 'end', false)], approvals: pending } satisfies BridgeData, bleed: true },
  beforeEach: returning,
  render: () => <ReturningUser />,
}

// Settings stories live in settings/settings.stories.tsx (Screens/Settings).

// Inbox (F2.5b): "now" is pinned just after the recordings so ages and the recent-runs strip are stable.
const afterFixtures = new Date(Math.max(...[demoApprove, demoReject, exhaustedRetries].map((e) => Date.parse(e[0]!.timestamp))) + 3600 * 1000)
const inbox = (b: BridgeData, play?: S['play']): S => ({
  parameters: { bridge: b },
  // The Inbox fills the height it is given, as it fills the app's content area.
  render: () => (
    <div style={{ height: 'calc(100vh - 16px)' }}>
      <Inbox onOpenRun={noop} onNewRun={noop} onOpenGraph={noop} onAllRuns={noop} nowOverride={afterFixtures} />
    </div>
  ),
  play,
})
/** Waits until `selector` matches (the bridge answers asynchronously); a story whose element never appears fails. */
async function waitFor(root: HTMLElement, selector: string, timeoutMs = 3000): Promise<HTMLElement> {
  const end = Date.now() + timeoutMs
  for (;;) {
    const found = root.querySelector<HTMLElement>(selector)
    if (found) return found
    if (Date.now() > end) throw new Error(`story: ${selector} never appeared`)
    await new Promise((r) => setTimeout(r, 25))
  }
}
const clickSelector = (selector: string, then?: string): S['play'] => async ({ canvasElement }) => {
  ;(await waitFor(canvasElement, selector)).click()
  if (then) await waitFor(canvasElement, then)
}
// An interrupted run: the demo recording cut while two branches were running, under its own run ID.
const interrupted = asRun(runningParallel, '7d2e91b4-0c55-4a8e-9f1d-3b6a2c8e5f10')
const triage: BridgeData = {
  runs: [run(waitingForHuman, 'running', 'open'), run(demoReject, 'failed', 'end'), run(exhaustedRetries, 'failed', 'end', false), run(interrupted, 'interrupted', 'end'), run(asRun(runningParallel, 'c41f08a2-9b3d-4e7a-8d65-1f2e3a4b5c6d'), 'running', 'open')],
  approvals: pending,
}
export const InboxEmpty: S = inbox({ runs: [run(demoApprove, 'succeeded', 'end')] })
export const InboxNoRuns: S = inbox({ runs: [] })
export const InboxBusy: S = inbox({ runs: [run(runningParallel, 'running', 'open'), run(demoReject, 'succeeded', 'end'), run(exhaustedRetries, 'succeeded', 'end', false)] })
export const InboxNeedsAttention: S = inbox(triage)
export const InboxFailedSelected: S = inbox(triage, clickSelector('[data-testid="inbox-item"][data-kind="failed"]', '[data-testid="inbox-detail"][data-kind="failed"]'))
export const InboxRetriesUsedUp: S = inbox({ runs: [run(exhaustedRetries, 'failed', 'end', false)] })
export const InboxInterruptedSelected: S = inbox(triage, clickSelector('[data-testid="inbox-item"][data-kind="interrupted"]', '[data-testid="inbox-detail"][data-kind="interrupted"]'))
export const InboxRunningSelected: S = inbox(triage, clickSelector('[data-testid="inbox-item"][data-kind="running"]', '[data-testid="inbox-nodes"]'))
// ADR-0079: Stop run in the Inbox detail of a running item; the recorded events then end it.
export const InboxRunningCancel: S = inbox(
  { runs: [{ ...recorded(cancelRunning, 'running', cancelGraph, cancelYaml, 'open'), cancel: { after: [] } }] },
  async (ctx) => {
    await clickSelector('[data-testid="inbox-item"][data-kind="running"]', '[data-testid="run-stop"]')!(ctx)
    await clickSelector('[data-testid="run-stop"]', '[data-testid="run-stop-confirm"]')!(ctx)
    await clickSelector('[data-testid="run-stop-confirm"]', '[data-testid="run-cancel"][data-state="pending"]')!(ctx)
  },
)
export const InboxFilterStopped: S = inbox(triage, clickSelector('[data-testid="inbox-filter-stopped"]', '[data-testid="inbox-filter-stopped"][aria-pressed="true"]'))
export const InboxFilterEmpty: S = inbox({ runs: [run(demoReject, 'failed', 'end')] }, clickSelector('[data-testid="inbox-filter-approvals"]', '[data-testid="inbox-filter-empty"]'))
// Decided here: the request succeeds, the recorded approval_decided arrives, the list drops the approval; the row stays dimmed with its decision.
export const InboxDecidedHere: S = inbox(
  {
    runs: [{ ...run(waitingForHuman, 'running', 'open'), afterDecision: demoApprove.slice(waitingForHuman.length) }, run(demoReject, 'failed', 'end')],
    approvals: pending,
  },
  clickSelector('[data-testid="inbox-approve"]', '[data-testid="inbox-item"].done'),
)
/** Fails the story (and so the story smoke) when a rendered behaviour does not hold. */
function check(ok: boolean, message: string): void {
  if (!ok) throw new Error(`story: ${message}`)
}
async function until(test: () => boolean, message: string, timeoutMs = 4000): Promise<void> {
  const end = Date.now() + timeoutMs
  while (!test()) {
    if (Date.now() > end) throw new Error(`story: ${message}`)
    await new Promise((r) => setTimeout(r, 25))
  }
}
/** Types as a person would, so React's onChange sees it. */
function typeInto(input: HTMLInputElement, value: string): void {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, value)
  input.dispatchEvent(new Event('input', { bubbles: true }))
}
// roadmap: F2.5b-AC6 (rendered): a newer approval arriving while one is shown never swaps the detail.
const otherRun = asRun(waitingForHuman, 'b9d3f1e2-7a6c-4d58-9e21-0c4b8a7f6d13')
const otherApproval = approvalsOf(otherRun).map((a) => ({ ...a, node_run_id: `${a.node_run_id}-other` }))
export const InboxStaysOnShownItem: S = inbox(
  { runs: [run(waitingForHuman, 'running', 'open'), run(otherRun, 'running', 'open')], approvals: pending, laterApprovals: [...otherApproval, ...pending] },
  async ({ canvasElement }) => {
    const input = (await waitFor(canvasElement, '[data-testid="inbox-decide"] input')) as HTMLInputElement
    typeInto(input, 'ship it')
    const rows = () => [...canvasElement.querySelectorAll<HTMLElement>('[data-testid="inbox-item"][data-kind="approval"]')]
    await until(() => rows().length === 2, 'the second approval never arrived')
    check(rows()[0]!.textContent!.includes(otherRun[0]!.run_id.slice(0, 8)), 'the newer approval sorts first')
    const shown = canvasElement.querySelector('[data-testid="inbox-item"][aria-current="true"]')
    check(!!shown?.textContent?.includes(rid(waitingForHuman).slice(0, 8)), 'the approval being read stays selected')
    check(canvasElement.querySelector<HTMLInputElement>('[data-testid="inbox-decide"] input')?.value === 'ship it', 'the typed reason is kept')
  },
)
// roadmap: F2.5b-AC6 (rendered): focus follows the person's own decision only, and is used once.
export const InboxKeyboardFocus: S = inbox(
  { runs: [{ ...run(waitingForHuman, 'running', 'open'), afterDecision: demoApprove.slice(waitingForHuman.length) }, run(demoReject, 'failed', 'end')], approvals: pending },
  async ({ canvasElement }) => {
    ;(await waitFor(canvasElement, '[data-testid="inbox-approve"]')).click()
    const next = await waitFor(canvasElement, '[data-testid="inbox-next"]')
    await until(() => document.activeElement === next, 'focus moves to Next after the decision')
    await until(() => canvasElement.querySelector('[data-testid="inbox-announce"]')!.textContent !== '', 'the decision is announced')
    next.click()
    await waitFor(canvasElement, '[data-testid="inbox-detail"][data-kind="failed"]')
    await until(() => document.activeElement?.tagName === 'H2', 'after Next the new headline takes focus')
    const filter = await waitFor(canvasElement, '[data-testid="inbox-filter-stopped"]')
    filter.focus()
    filter.click()
    await waitFor(canvasElement, '[data-testid="inbox-filter-stopped"][aria-pressed="true"]')
    await new Promise((r) => setTimeout(r, 100))
    check(document.activeElement === filter, 'changing the filter keeps focus on the filter')
    const all = await waitFor(canvasElement, '[data-testid="inbox-filter-all"]')
    all.click()
    const held = await waitFor(canvasElement, '[data-testid="inbox-item"][data-held="true"]')
    held.focus()
    held.click()
    await waitFor(canvasElement, '[data-testid="inbox-decided"]')
    await new Promise((r) => setTimeout(r, 100))
    check(document.activeElement === held, 'opening an item decided earlier keeps focus on its row')
    check(canvasElement.querySelector('[data-testid="inbox-announce"]')!.textContent === '', 'opening it announces nothing')
  },
)
// The listed run cannot be read: the detail says so and deciding is off with the reason.
export const InboxRunNotFound: S = inbox({ runs: [{ ...run(waitingForHuman, 'running', 'open'), unreadable: true }], approvals: pending }, async ({ canvasElement }) => {
  await waitFor(canvasElement, '[data-testid="inbox-run-not-found"]')
})
// The list still shows the approval while the stream already carries the decision: the moment right after deciding.
export const InboxDecided: S = inbox({ runs: [run(demoApprove, 'succeeded', 'end')], approvals: pending })
export const InboxDecisionError: S = inbox({ runs: [run(waitingForHuman, 'running', 'open')], approvals: pending, decisionFailure: { status: 500, message: 'request failed (500)' } }, clickSelector('[data-testid="inbox-approve"]', '[data-testid="inbox-decide"] [role="alert"]'))
export const InboxConnectionLost: S = inbox({ runs: [run(waitingForHuman, 'running', 'lost')], approvals: pending })

// Loading and error states of every screen that reads from the engine.
const hang: BridgeData = { runs: [], hang: true }
const down: BridgeData = { runs: [], unreachable: true }
export const RunsListLoading: S = { parameters: { bridge: hang }, render: () => <RunsList onOpen={noop} /> }
export const RunsListError: S = { parameters: { bridge: down }, render: () => <RunsList onOpen={noop} /> }
export const InboxLoading: S = inbox(hang)
export const InboxError: S = inbox(down)
export const ApprovalsLoading: S = { parameters: { bridge: hang }, render: () => <Approvals onOpen={noop} /> }
export const ApprovalsError: S = { parameters: { bridge: down }, render: () => <Approvals onOpen={noop} /> }
export const FullAppShellEngineDown: S = {
  parameters: { bridge: down, bleed: true },
  beforeEach: returning,
  render: () => <ReturningUser />,
}
// roadmap: F2.10-AC3 (rendered): the Inbox approval detail adds the recorded diff of the gated Agent attempt.
export const InboxApprovalWithDiff: S = inbox({ runs: [diffRun], approvals: approvalsOf(agentDiffWaiting) }, async ({ canvasElement }) => {
  const section = await waitFor(canvasElement, '[data-testid="inbox-diff"]')
  check(section.querySelectorAll('[data-testid="diff-file"]').length === 3, 'the diff section lists the three files of the approved attempt')
})

// roadmap: F2.10-AC4 (rendered): hidden characters are marked, the cut value says so and every changed file can be listed.
const untrustedRun = recorded(agentDiffUntrustedText, 'running', agentDiffGraph, agentDiffYaml, 'open')
/** Lists every changed file under `root` and checks the marks the approver relies on. */
async function readUntrusted(root: HTMLElement) {
  const toggle = (await waitFor(root, '[data-testid="context-files-toggle"]')) as HTMLButtonElement
  check(!!root.querySelector('[data-testid="context-cut"]'), 'a cut context value says so')
  check(!!root.querySelector('.ev-mark'), 'a hidden character is marked')
  toggle.click()
  await until(() => root.querySelectorAll('[data-testid="context-file"]').length === untrustedFileCount, 'every changed file is listed')
}
export const InspectorWaitingForHumanUntrustedText: S = {
  ...inspectorOf(untrustedRun),
  play: async (ctx) => {
    await openStep('approve')!(ctx)
    await readUntrusted(ctx.canvasElement)
  },
}
export const InboxApprovalUntrustedText: S = inbox({ runs: [untrustedRun], approvals: approvalsOf(agentDiffUntrustedText) }, async ({ canvasElement }) => readUntrusted(canvasElement))
export const ApprovalsUntrustedText: S = { parameters: { bridge: { runs: [untrustedRun], approvals: approvalsOf(agentDiffUntrustedText) } satisfies BridgeData }, render: () => <Approvals onOpen={noop} /> }

// roadmap: F2.5j-AC1
// roadmap: F2.5j-AC2
// roadmap: F2.5j-AC3
// Exercise the real shell. Every return remounts its list over the fixture bridge.
export const ReturnToQueue: S = {
  parameters: { bridge: triage, bleed: true },
  beforeEach: returning,
  render: () => <ReturningUser />,
  play: async ({ canvasElement }) => {
    const find = (id: string) => waitFor(canvasElement, `[data-testid="${id}"]`)
    const recent = await find('side-recent-toggle')
    const later = await find('side-later-toggle')
    check(!later.closest('details')!.open, 'Later starts closed')
    recent.click()
    later.click()
    check(!recent.closest('details')!.open && later.closest('details')!.open, 'independent disclosures')
    check((await find('nav-projects')).getAttribute('aria-disabled') === 'true', 'deferred routes remain inert')
    later.click()
    await waitFor(canvasElement, '[data-testid="inbox-item"][data-kind="interrupted"]')
    ;(await find('inbox-filter-stopped')).click()
    ;(await waitFor(canvasElement, '[data-testid="inbox-item"][data-kind="interrupted"]')).click()
    await waitFor(canvasElement, '[data-testid="inbox-detail"][data-kind="interrupted"]')
    ;(await find('inbox-open-run')).click()
    ;(await find('run-return')).click()
    const detail = await find('inbox-detail')
    check(detail.dataset.kind === 'interrupted', 'restore the chosen item')
    check((await find('inbox-filter-stopped')).getAttribute('aria-pressed') === 'true', 'restore the filter')
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
      for (const element of [detail, await find('inbox'), recent]) {
        check(getComputedStyle(element).animationName === 'none', 'respect reduced motion')
      }
    }
  },
}

export const ReturnToHistory: S = {
  ...ReturnToQueue,
  parameters: { bleed: true, bridge: { capabilities: { report: allAvailable }, runs: [
    withSource(run(demoReject, 'failed', 'end'), 'tarmind', 'main', '1234567890ab'),
    run(interrupted, 'interrupted', 'end'),
  ] } },
  play: async ({ canvasElement }) => {
    const find = (id: string) => waitFor(canvasElement, `[data-testid="${id}"]`)
    ;(await waitFor(canvasElement, '.projects button:has(bdi[title="tarmind"])')).click()
    check(((await find('runs-filter-repo')) as HTMLSelectElement).value === 'name:tarmind', 'project filters history')
    ;(await waitFor(canvasElement, '.projects button:first-of-type')).click()
    await until(() => (canvasElement.querySelector('#runs-filter-repo') as HTMLSelectElement)?.value === '', 'all projects clears the filter')
    const graph = (await find('runs-filter-graph')) as HTMLSelectElement
    graph.value = graph.options[1]!.value
    graph.dispatchEvent(new Event('change', { bubbles: true }))
    ;(await find('runs-group-graph')).click()
    await find('run-group')
    ;(await find('run-open')).click()
    ;(await find('run-back')).click()
    check(((await find('runs-filter-graph')) as HTMLSelectElement).value === graph.value, 'restore graph filter')
    check((await find('runs-group-graph')).getAttribute('aria-pressed') === 'true', 'restore grouping')
  },
}

// roadmap: F2.5j-AC2
export const ReturnToApprovals: S = {
  ...ReturnToQueue,
  parameters: {
    bleed: true,
    bridge: {
      runs: [diffRun, { ...run(waitingForHuman, 'running', 'open'), afterDecision: demoApprove.slice(waitingForHuman.length) }],
      approvals: [...approvalsOf(agentDiffWaiting), ...pending],
    } satisfies BridgeData,
  },
  play: async ({ canvasElement }) => {
    const find = (selector: string) => waitFor(canvasElement, selector)
    ;(await find('[data-testid="nav-approvals"]')).click()
    ;(await find('[data-testid="approval-row"] + [data-testid="approval-row"]')).click()
    await find('[data-testid="approval-row"] + [data-testid="approval-row"][aria-pressed="true"]')
    const open = async () => (await find('[data-testid="approval-card"] .card-head button')).click()
    await open()
    ;(await find('[data-testid="run-return"]')).click()
    await find('[data-testid="approval-row"] + [data-testid="approval-row"][aria-pressed="true"]')
    await open()
    ;(await find('[data-testid="run-inspector"] [data-testid="approval-box"] .btn.primary')).click()
    await find('[data-testid="run-status"][data-run-status="succeeded"]')
    ;(await find('[data-testid="run-return"]')).click()
    await find('[data-testid="approval-row"][aria-pressed="true"]')
    check(canvasElement.querySelectorAll('[data-testid="approval-row"]').length === 1, 'drop the decided row on return')
  },
}
