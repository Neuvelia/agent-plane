import { useState } from 'react'
import { approvalContext } from '../approvalContext'
import { AttemptCompare } from '../AttemptCompare'
import { canCompare, defaultPair } from '../compare'
import { endingRedCheck, failureSentence } from '../failureReason'
import { useI18n } from '../i18n'
import type { MessageKey } from '../i18n'
import { ActivityView, AttemptInputSummary, ChangedFiles, NodeFacts } from '../nodeDetailView'
import { ApprovalBox } from '../approvalBox'
import { DataTab } from '../nodeDataView'
import { attemptInRun, nodeView, type Attempt, type CheckView, type NodeView, type RunView } from '../reducer'
import type { GraphSummary } from '../types'
import { useRunValues } from '../useRunValues'
import { displayText } from '../editor/valueText'
import { SafeText } from '../safeText'
import { clock, TYPE_KEYS, type Step } from './model'
import { ChangedCard, CheckCard, Section, Skeleton, Tabs, type TabSpec } from './parts'
import { Spinner } from './glyphs'
import { CheckOutput, FullLog } from './FullLog'
import { BaselineSection } from './BaselineSection'
import { TierLine } from './TierLine'
import { AttemptUsage, NodeUsageSection } from './UsageSection'

/** Lines of evidence output quoted as feedback; the full output is in the check card. */
const FEEDBACK_LINES = 12

/** What the next attempt receives (ADR-0014): the check's reason and the tail of its output, as recorded. */
function FeedbackQuote({ check }: { check: CheckView }) {
  const { t } = useI18n()
  const output = check.evidence.map((e) => e.stdout || e.stderr || '').filter(Boolean).join('\n').replace(/\n+$/, '')
  const lines = output ? output.split('\n') : []
  return (
    <p className="ri-quote" data-testid="ri-feedback">
      <SafeText text={check.reason || t('ri.check.noReason')} />
      {lines.length > 0 && <SafeText text={`\n\n${lines.slice(-FEEDBACK_LINES).join('\n')}`} />}
    </p>
  )
}

// The detail column (F2.5g): the selected attempt told in the order it
// happened (changed, checked, told), a live attempt, or one step.

type Tab = 'summary' | 'log' | 'data' | 'activity' | 'compare' | 'facts'

/**
 * The streamed log, then for a Shell step the stored full log (F3.5). The list is
 * read again when an attempt starts or the node ends: a log is recorded before either.
 */
function LogView({ runId, node, attempt, kind }: { runId?: string; node: NodeView; attempt?: Attempt; kind?: string }) {
  const { t } = useI18n()
  const text = attempt ? attempt.log : node.log
  return (
    <>
      {!attempt && node.logDroppedChars ? (
        <div className="mu" data-testid="log-dropped">
          {t('node.logDropped', { count: node.logDroppedChars })}
        </div>
      ) : null}
      <pre className="ri-code plain ri-log" data-testid="node-log" tabIndex={0} aria-label={t('node.log')}>
        <SafeText text={text || t('node.noLog')} />
      </pre>
      {kind === 'shell' && runId !== undefined && <FullLog runId={runId} nodeId={node.id} attemptId={attempt?.id} revision={`${node.status}:${node.attempts.length}`} />}
      {node.startedAt !== undefined && runId !== undefined && <CheckOutput runId={runId} nodeId={node.id} attemptId={attempt?.id} revision={`${node.status}:${node.attempts.length}`} />}
    </>
  )
}

/** Values recorded for this node (ADR-0023); read from their own stream only while shown. */
function ValuesView({ runId, nodeId }: { runId: string; nodeId: string }) {
  const { t } = useI18n()
  const { load, values } = useRunValues(runId)
  if (load === 'loading' || load === 'idle') return <div className="mu">{t('ri.values.loading')}</div>
  if (!values) return <div className="mu">{t('ri.values.unavailable')}</div>
  const mine = Object.values(values.slots).flatMap((s) => (s.kind === 'value' && s.value.nodeId === nodeId ? [s.value] : []))
  if (mine.length === 0) return <div className="mu" data-testid="ri-values-none">{t(values.valueEvents === 0 ? 'ri.values.notRecorded' : 'ri.values.none')}</div>
  return (
    <div className="ri-card" data-testid="ri-values">
      {mine.map((v) => (
        <div key={v.port}>
          <div className="ri-row">
            <span className="v mono">{v.port}</span>
            <span className="mono mu">
              {v.type} · {t('ri.values.bytes', { count: v.sizeBytes })}
            </span>
            {v.redacted && <span className="ri-tag mu">{t('ri.values.redacted')}</span>}
            {v.truncated && <span className="ri-tag mu">{t('ri.values.truncated')}</span>}
          </div>
          {v.value !== undefined && <pre className="ri-code plain">{displayText(v.value)}</pre>}
        </div>
      ))}
    </div>
  )
}

// The design's "Values" tab is the F2.7 Data tab: every declared input with the recorded value of
// its source and every output with its accepted value (see F2.5g "Integration with F2.7").
function useTabs(node: NodeView, withData: boolean): TabSpec<Tab>[] {
  const { t } = useI18n()
  return [
    { value: 'summary', label: t('ri.tab.summary'), testId: 'tab-summary' },
    { value: 'log', label: t('ri.tab.log'), testId: 'tab-log' },
    ...(withData ? [{ value: 'data' as const, label: t('data.tab'), testId: 'tab-data' }] : []),
    { value: 'activity', label: t('node.activity'), testId: 'tab-activity' },
    ...(canCompare(node) ? [{ value: 'compare' as const, label: t('compare.tab'), testId: 'tab-compare' }] : []),
    { value: 'facts', label: t('ri.tab.facts'), testId: 'tab-facts' },
  ]
}

function Feedback({ attempt, step, run }: { attempt: Attempt; step: Step; run: RunView }) {
  const { t } = useI18n()
  const check = attempt.check
  if (!check) return null
  if (attempt.outcome === 'accepted')
    return (
      <Section n={3} title={t('ri.told.accepted')} testId="ri-told">
        <p className="ri-p small">{t('ri.told.acceptedText')}</p>
      </Section>
    )
  const next = attemptInRun(step.attempts, attempt, attempt.number + 1)
  const last = attempt.number >= step.max
  // A check that could not run ends the loop: nothing is sent, whatever the budget.
  const broken = !next && nodeView(run, step.id).failureKind === 'check_broken'
  const title: MessageKey = next ? 'ri.told.next' : broken ? 'ri.told.notSent' : last ? 'ri.told.noneLeft' : run.status === 'running' && !attempt.nodeRunLost ? 'ri.told.willBe' : 'ri.told.notSent'
  return (
    <Section n={3} title={t(title, { n: attempt.number + 1 })} testId="ri-told">
      <FeedbackQuote check={check} />
    </Section>
  )
}

function AttemptSummary({ run, node, attempt, kind, step }: { run: RunView; node: NodeView; attempt: Attempt; kind?: string; step: Step }) {
  const { t } = useI18n()
  const agent = kind === 'agent'
  return (
    <>
      <Section n={1} title={t(agent ? 'ri.changed.agent' : 'ri.changed.command')} testId="ri-changed-sec">
        {agent ? (
          <ChangedCard run={run} node={node} attempt={attempt} kind={kind} />
        ) : (
          <div className="ri-card">
            <pre className="ri-code plain" tabIndex={0} aria-label={t('node.log')}>
              <SafeText text={attempt.log || t('node.noLog')} />
            </pre>
          </div>
        )}
      </Section>
      <Section n={2} title={attempt.check ? t('ri.check.said', { check: displayText(attempt.check.checkId) }) : t('ri.check.none')} muted={!attempt.check} testId="ri-check-sec">
        {attempt.check && <CheckCard check={attempt.check} />}
      </Section>
      <Feedback attempt={attempt} step={step} run={run} />
      {/* Only Agent calls record usage, so it shows also when the graph gives no type. */}
      {(agent || attempt.usage) && <AttemptUsage usage={attempt.usage} />}
    </>
  )
}

export function AttemptDetail({ run, step, attempt, kind, graph, onOpenSettings }: { run: RunView; step: Step; attempt: Attempt; kind?: string; graph: GraphSummary | null; onOpenSettings?: () => void }) {
  const { t } = useI18n()
  const node = nodeView(run, step.id)
  const [tab, setTab] = useState<Tab>('summary')
  const [pair, setPair] = useState<{ from: string; to: string } | null>(null)
  const tabs = useTabs(node, run.runId !== undefined)
  const view = tabs.some((x) => x.value === tab) ? tab : 'summary'
  const compared = pair ?? defaultPair(node)
  const a = step.attempts.find((x) => x.id === attempt.id)
  return (
    <div className="ri-col" data-testid="attempt">
      <div className="ri-dh">
        <h2>{t('ri.attempt.of', { n: attempt.number, max: attempt.max || step.max })}</h2>
        <span className="mu mono">
          {step.id}
          {clock(a?.durationMs) ? ` · ${clock(a?.durationMs)}` : ''}
        </span>
      </div>
      <TierLine attempt={attempt} />
      <Tabs tabs={tabs} value={view} onChange={setTab} label={t('ri.tabs')} />
      <div className="ri-panel" key={view}>
        {view === 'summary' && <AttemptSummary run={run} node={node} attempt={attempt} kind={kind} step={step} />}
        {view === 'log' && <LogView runId={run.runId} node={node} attempt={attempt} kind={kind} />}
        {view === 'data' && <DataTab runId={run.runId} summary={graph ?? undefined} nodeId={step.id} kind={kind} onOpenSettings={onOpenSettings} />}
        {view === 'activity' && <ActivityView run={run} node={node} />}
        {view === 'compare' && compared && <AttemptCompare run={run} node={node} kind={kind} from={compared.from} to={compared.to} onChange={setPair} />}
        {view === 'facts' && (
          <div className="ri-stack">
            <NodeFacts node={node} />
            <AttemptInputSummary input={attempt.input} />
            <ChangedFiles run={run} node={node} attempt={attempt} kind={kind} />
          </div>
        )}
      </div>
    </div>
  )
}

/** A running attempt: the feedback it got, placeholders until its gate checks it. */
export function LiveAttempt({ run, step, attempt, kind }: { run: RunView; step: Step; attempt: Attempt; kind?: string }) {
  const { t } = useI18n()
  const node = nodeView(run, step.id)
  const previous = attemptInRun(node.attempts, attempt, attempt.number - 1)
  const checkId = node.attempts.find((a) => a.check)?.check?.checkId
  const agent = kind === 'agent'
  return (
    <div className="ri-col" data-testid="attempt" data-live="true">
      <div className="ri-dh">
        <h2>{t('ri.attempt.of', { n: attempt.number, max: attempt.max || step.max })}</h2>
        <span className="ri-tag mu">
          <Spinner size={12} />
          {t('ri.state.running')}
        </span>
      </div>
      <TierLine attempt={attempt} />
      <Section n={1} title={t(previous ? 'ri.live.gotFeedback' : agent ? 'ri.live.gotTask' : 'ri.live.started')}>
        {previous?.check ? <FeedbackQuote check={previous.check} /> : <p className="ri-p small">{t(agent ? 'ri.live.taskNotRecorded' : 'ri.live.commandStarted')}</p>}
      </Section>
      <div aria-hidden="true">
        <Section n={2} muted title={t(agent ? 'ri.live.changing' : 'ri.live.running')}>
          <Skeleton />
        </Section>
      </div>
      {attempt.usage && <AttemptUsage usage={attempt.usage} />}
      <Section n={3} muted title={checkId ? t('ri.live.thenCheck', { check: checkId }) : t('ri.live.thenGate')}>
        <p className="ri-p small">{t('ri.live.resultsAppear')}</p>
      </Section>
    </div>
  )
}

function stepText(run: RunView, step: Step, graph: GraphSummary | null): { key: MessageKey; params: Record<string, string> } {
  const node = nodeView(run, step.id)
  const upstream = (graph?.edges ?? []).filter((e) => e.to === step.id).map((e) => e.from)
  const after = [...new Set(upstream)].join(', ')
  switch (step.status) {
    case 'succeeded':
      return { key: 'ri.node.succeeded', params: {} }
    case 'failed': {
      if (node.approval?.decision === 'rejected') return { key: 'ri.node.rejected', params: { comment: node.approval.comment ?? '' } }
      const sentence = failureSentence(node)
      if (sentence) return { key: sentence, params: {} }
      return { key: 'ri.node.failed', params: { reason: endingRedCheck(node)?.reason || (node.diagnosticCodes[0] ?? node.failureKind ?? '') } }
    }
    case 'running':
    case 'retrying':
      return { key: 'ri.node.running', params: {} }
    case 'waiting_human':
      return { key: 'ri.node.waiting', params: {} }
    case 'interrupted':
      return { key: 'ri.node.interrupted', params: {} }
    case 'cancelled':
      return { key: 'ri.node.cancelled', params: {} }
    case 'skipped':
      return after ? { key: 'ri.node.skippedAfter', params: { after } } : { key: 'ri.node.skipped', params: {} }
    default:
      if (run.status !== 'running') return { key: 'ri.node.neverStarted', params: {} }
      return after ? { key: 'ri.node.waitsFor', params: { after } } : { key: 'ri.node.notYet', params: {} }
  }
}

const STATE_TAG: Record<string, { key: MessageKey; tone: string }> = {
  succeeded: { key: 'ri.state.succeeded', tone: 'ok' },
  failed: { key: 'ri.state.failed', tone: 'bad' },
  running: { key: 'ri.state.running', tone: 'brand' },
  retrying: { key: 'ri.state.running', tone: 'brand' },
  waiting_human: { key: 'ri.state.waiting', tone: 'warn' },
  interrupted: { key: 'ri.state.interrupted', tone: 'warn' },
  cancelled: { key: 'ri.state.cancelled', tone: 'mu' },
}

/** One step that is not a loop attempt: what it did or why it did not run, then its output. */
export function StepDetail({ run, step, graph, lost, onOpenNode, onOpenSettings }: { run: RunView; step: Step; graph: GraphSummary | null; lost: boolean; onOpenNode?: (id: string) => void; onOpenSettings?: () => void }) {
  const { t } = useI18n()
  const node = nodeView(run, step.id)
  const [tab, setTab] = useState<Tab>('summary')
  const started = node.startedAt !== undefined || node.log !== '' || node.approval !== undefined
  const tabs = useTabs(node, run.runId !== undefined).filter((x) => x.value !== 'compare')
  const view = started && tabs.some((x) => x.value === tab) ? tab : 'summary'
  const text = stepText(run, step, graph)
  const tag = STATE_TAG[step.status] ?? { key: 'ri.state.notStarted' as const, tone: 'mu' }
  const upstream = graph?.edges.filter((e) => e.to === step.id).map((e) => e.from) ?? []
  return (
    <div className="ri-col" data-testid="node-panel">
      <div className="ri-dh">
        <h2 className="mono">{step.id}</h2>
        <span className="mu">{TYPE_KEYS[step.type] ? t(TYPE_KEYS[step.type]!) : step.type}</span>
        <span className={`ri-tag ${tag.tone}`} data-testid="ri-node-state">
          {t(tag.key)}
        </span>
      </div>
      {started && <Tabs tabs={tabs} value={view} onChange={setTab} label={t('ri.tabs')} />}
      <div className="ri-panel" key={view}>
        {view === 'summary' && (
          <>
            <p className="ri-p" data-testid="ri-node-text">
              <SafeText text={t(text.key, text.params)} />
            </p>
            {node.abandoned !== undefined && (
              <p className="ri-p ri-bad" data-testid="abandoned">
                {t('node.abandoned', { reason: node.abandoned })}
              </p>
            )}
            {step.status === 'waiting_human' && node.approval && run.runId && node.nodeRunId && (
              <ApprovalBox runId={run.runId} nodeRunId={node.nodeRunId} prompt={node.approval.prompt} context={node.approval.context} disabled={lost} upstream={approvalContext(run, upstream)} onOpenNode={onOpenNode} blastRadius={node.approval.blastRadius} />
            )}
            {node.approval?.decision && (
              <Section title={t('node.decision')} testId="decision">
                <div className="ri-card">
                  <div className="ri-row">
                    <span className={`ri-tag ${node.approval.decision === 'approved' ? 'ok' : 'bad'}`}>{t(node.approval.decision === 'approved' ? 'status.approval.approved' : 'status.approval.rejected')}</span>
                    {node.approval.comment && <span className="v"><SafeText text={node.approval.comment} /></span>}
                  </div>
                </div>
              </Section>
            )}
            <BaselineSection baseline={node.baseline} />
            {node.check && (
              <Section title={t('ri.check.said', { check: displayText(node.check.checkId) })} testId="ri-check-sec">
                <CheckCard check={node.check} />
              </Section>
            )}
            {step.type === 'agent' && started && (
              <Section title={t('ri.changed.agent')}>
                <ChangedCard run={run} node={node} kind={step.type} />
              </Section>
            )}
            <NodeUsageSection node={node} graph={graph} />
            <Section title={t('ri.output')}>{started && run.runId ? <ValuesView runId={run.runId} nodeId={step.id} /> : <div className="ri-card"><div className="ri-row mu">{t('ri.values.noneYet')}</div></div>}</Section>
          </>
        )}
        {view === 'log' && <LogView runId={run.runId} node={node} kind={step.type} />}
        {view === 'data' && <DataTab runId={run.runId} summary={graph ?? undefined} nodeId={step.id} kind={step.type} onOpenSettings={onOpenSettings} />}
        {view === 'activity' && <ActivityView run={run} node={node} />}
        {view === 'facts' && (
          <div className="ri-stack">
            <NodeFacts node={node} />
            <ChangedFiles run={run} node={node} kind={step.type} />
          </div>
        )}
      </div>
    </div>
  )
}
