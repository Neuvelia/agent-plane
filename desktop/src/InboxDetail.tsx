import { useEffect, useRef, useState, type ReactNode } from 'react'
import { decide } from './api'
import { ContextValue } from './approvalBox'
import { approvalContext } from './approvalContext'
import { readBlastRadius } from './blastRadius'
import { BlastRadiusSummary } from './blastRadiusView'
import { useConnectionReport } from './connection'
import { ContextFileLines } from './contextFiles'
import { DiffFiles } from './diffView'
import { displayText } from './editor/valueText'
import { SafeText } from './safeText'
import { useRunStream } from './hooks'
import { RunCancel, type RunCancelLook } from './RunCancel'
import { RunResume } from './RunResume'
import type { ResumeRequest } from './useRunResume'
import type { InboxItem, InboxKind } from './inbox'
import { acceptedNodes, activeNode, failureText, lastAttempt, nodeRows, stopNode } from './inboxRun'
import type { MessageKey } from './i18n'
import { useI18n } from './i18n'
import { formatDuration } from './insight'
import { nodeView, type CheckView, type RunView } from './reducer'
import { unfinishedSearch } from './secretSearch'
import { LoadingState } from './states'
import { ApprovalPill } from './status'
import type { GraphSummary } from './types'
import { Glyph, nodeGlyph, type GlyphKind } from './ui/glyphs'
import { Pill } from './ui/primitives'

// F2.5b: the selected Inbox item, as on the Tarmind Dashboard UX canvas. Everything
// below the headline is read from the run's own event stream (src/reducer.ts);
// the lists only say what to show.

type T = ReturnType<typeof useI18n>['t']

export const KIND_GLYPH: Record<InboxKind, GlyphKind> = { approval: 'approval', failed: 'bad', interrupted: 'paused', running: 'running' }

const CANCEL_LOOK: RunCancelLook = { danger: 'ib-btn bad', plain: 'ib-btn' }
const RESUME_LOOK = { primary: 'ib-btn pr', plain: 'ib-btn' }

function Section({ title, children, testId }: { title: ReactNode; children: ReactNode; testId?: string }) {
  return (
    <section className="inbox-sec" data-testid={testId}>
      <h3 className="inbox-label">{title}</h3>
      {children}
    </section>
  )
}

function Line({ glyph, name, muted = false, children }: { glyph?: ReactNode; name: ReactNode; muted?: boolean; children?: ReactNode }) {
  return (
    <li className="inbox-line">
      <span className="inbox-line-glyph">{glyph}</span>
      <span className={muted ? 'inbox-line-name mono mu' : 'inbox-line-name mono'}>{name}</span>
      {children}
    </li>
  )
}

/** The headline and the sentence under it, from the item and what the events say so far. */
function headline(item: InboxItem, run: RunView, t: T): { title: string; lede: string } {
  const graph = item.graphId
  if (item.kind === 'approval') {
    const a = item.approval
    return { title: a?.prompt || t('approval.defaultPrompt'), lede: t('inbox.lede.approval', { node: a?.node_id ?? '' }) }
  }
  if (item.kind === 'interrupted' && ['succeeded', 'failed', 'cancelled'].includes(run.status)) return { title: t('inbox.head.ended', { graph }), lede: t('inbox.lede.ended') }
  // Before the stream has replayed, the last sequence is not known yet.
  if (item.kind === 'interrupted') return { title: t('inbox.head.interrupted', { graph }), lede: run.lastSequence > 0 ? t('inbox.lede.interrupted', { sequence: run.lastSequence }) : t('common.loading') }
  if (item.kind === 'running') {
    const active = activeNode(run)
    const last = active && lastAttempt(active.node)
    const title = active ? t('inbox.head.runningAt', { graph, node: active.node.id }) : t('inbox.head.running', { graph })
    const lede =
      active?.status === 'retrying' && last ? t('inbox.lede.retrying', { number: last.number, max: last.max, node: active.node.id })
      : active?.status === 'waiting_human' ? t('inbox.lede.waitingHuman', { node: active.node.id })
      : t('inbox.lede.running')
    return { title, lede }
  }
  const stopped = stopNode(run)
  if (!stopped) return { title: t('inbox.head.failed', { graph }), lede: t(run.failureKind === 'graph_output' ? 'inbox.lede.graphOutput' : 'inbox.lede.runFailed') }
  const last = lastAttempt(stopped)
  // A check that could not run (check_broken) ends the step for that reason, not for its budget.
  const lede = stopped.failureKind !== 'check_broken' && last && last.max > 1 && stopped.attempts.length >= last.max ? t('inbox.lede.attemptsUsed', { used: stopped.attempts.length, max: last.max }) : t('inbox.lede.nodeFailed', { node: stopped.id })
  return { title: t('inbox.head.failedAt', { graph, node: stopped.id }), lede }
}

const verdictGlyph = (check: CheckView): GlyphKind => (unfinishedSearch(check) ? 'idle' : check.verdict === 'green' ? 'ok' : check.verdict === 'red' ? 'bad' : 'idle')

/** The recorded reason of a check, led by the words for a secret search that was not finished. */
function CheckReason({ check }: { check?: CheckView }) {
  const { t } = useI18n()
  if (!check) return <>{t('approval.context.noCheck')}</>
  const search = unfinishedSearch(check)
  return <SafeText text={search ? `${t(search)} · ${check.reason}` : check.reason} />
}

/**
 * What the gate depends on (F2.10 approval context): the recorded blast radius as GET /approvals
 * returned it (F3.9d), then the changed files, the recorded diff and the check of each direct
 * dependency's last attempt.
 */
function ApprovalBody({ item, run, graph }: { item: InboxItem; run: RunView; graph: GraphSummary | null }) {
  const { t } = useI18n()
  const node = item.approval?.node_id ?? ''
  const upstream = approvalContext(run, graph ? graph.edges.filter((e) => e.to === node).map((e) => e.from) : [])
  const observed = upstream.filter((u) => u.files && u.files.length > 0)
  // Only recorded diffs get a section here; "not recorded" is said in the node panel.
  const recorded = upstream.filter((u) => u.diff)
  const context = item.approval?.context ?? []
  return (
    <>
      <Section title={t('blast.title')} testId="inbox-blast">
        <BlastRadiusSummary value={readBlastRadius(item.approval?.blast_radius)} />
      </Section>
      {observed.length > 0 && (
        <Section title={t('inbox.sec.changed')} testId="inbox-changed">
          <ul className="inbox-lines">
            {observed.map((u) => (
              <ContextFileLines key={`${item.key}:${u.nodeId}`} files={u.files!} outside={u.outside} line={(key, content) => <Line key={key} name={content}><span className="inbox-line-value mu">{u.nodeId}</span></Line>} />
            ))}
            {observed.filter((u) => u.incomplete).map((u) => <Line key={`${u.nodeId}:incomplete`} name={u.nodeId} muted><span className="inbox-line-value mu" data-testid="context-files-incomplete">{t('approval.context.incomplete')}</span></Line>)}
            {observed.filter((u) => u.unlabelled).map((u) => <Line key={`${u.nodeId}:unlabelled`} name={u.nodeId} muted><span className="inbox-line-value mu" data-testid="context-files-unlabelled">{t('approval.context.unlabelled')}</span></Line>)}
          </ul>
        </Section>
      )}
      {recorded.length > 0 && (
        <Section title={t('inbox.sec.diff')} testId="inbox-diff">
          {recorded.map((u) => (
            <div key={u.nodeId} className="stack">
              <span className="mono mu">{u.nodeId}</span>
              <DiffFiles diff={u.diff!} />
            </div>
          ))}
        </Section>
      )}
      {upstream.length > 0 && (
        <Section title={t('inbox.sec.evidence')} testId="inbox-evidence">
          <ul className="inbox-lines">
            {upstream.map((u) => (
              <Line key={u.nodeId} glyph={<Glyph kind={u.check ? verdictGlyph(u.check) : 'idle'} />} name={u.check ? <SafeText text={`${u.nodeId} · ${u.check.checkId}`} /> : u.nodeId}>
                <span className="inbox-line-value mu"><CheckReason check={u.check} /></span>
              </Line>
            ))}
          </ul>
        </Section>
      )}
      {context.length > 0 && (
        <Section title={t('approvals.context')} testId="inbox-context">
          <ul className="inbox-lines">
            {context.map((c) => (
              <Line key={c.name} name={<SafeText text={c.name} />}>
                <span className="inbox-line-value"><ContextValue value={c.value} truncated={c.truncated} /></span>
              </Line>
            ))}
          </ul>
        </Section>
      )}
    </>
  )
}

function FailedBody({ run }: { run: RunView }) {
  const { t } = useI18n()
  const node = stopNode(run)
  if (!node) return null
  const failure = failureText(node)
  const rejected = node.approval?.decision
  return (
    <>
      {rejected && (
        <Section title={t('inbox.sec.decision')} testId="inbox-rejection">
          <ul className="inbox-lines">
            <Line glyph={<Glyph kind="bad" />} name={node.id}>
              <ApprovalPill decision={rejected} />
              {node.approval?.comment && <span className="inbox-line-value mu"><SafeText text={node.approval.comment} /></span>}
            </Line>
          </ul>
        </Section>
      )}
      {node.attempts.length > 0 && (
        <Section title={<>{t('inbox.sec.attemptsAt')} <span className="mono">{node.id}</span></>} testId="inbox-attempts">
          <ul className="inbox-lines">
            {node.attempts.map((a) => (
              <li key={a.id} className="inbox-line">
                <span className="inbox-attempt-no mono mu">{a.number}</span>
                <span className="inbox-line-value"><SafeText text={a.check?.reason ?? ''} /></span>
                {a.outcome && <span className="mono mu">{displayText(a.outcome)}</span>}
              </li>
            ))}
          </ul>
        </Section>
      )}
      {(failure.sentence || failure.reason || failure.output) && (
        <Section title={t('inbox.sec.lastFailure')} testId="inbox-failure">
          {failure.sentence && <p data-testid="inbox-failure-sentence">{t(failure.sentence)}</p>}
          {(failure.reason || failure.output) && (
            <pre className="inbox-code">
              {failure.reason && <span className="r"><SafeText text={failure.reason} /></span>}
              <SafeText text={failure.output ?? ''} />
            </pre>
          )}
        </Section>
      )}
    </>
  )
}

function InterruptedBody({ run }: { run: RunView }) {
  const { t } = useI18n()
  const stopped = run.order.map((id) => nodeView(run, id)).filter((n) => n.status === 'interrupted')
  return (
    <>
      <Section title={t('inbox.sec.survived')} testId="inbox-survived">
        <ul className="inbox-lines">
          {acceptedNodes(run).map((id) => (
            <Line key={id} glyph={<Glyph kind="ok" />} name={id}>
              <span className="mu">{t('inbox.kept')}</span>
            </Line>
          ))}
          {stopped.map((n) => {
            const last = lastAttempt(n)
            return (
              <Line key={n.id} glyph={<Glyph kind="paused" />} name={n.id}>
                <span className="mu">{last ? t('inbox.stoppedAt', { number: last.number }) : t('inbox.stopped')}</span>
              </Line>
            )
          })}
        </ul>
      </Section>
    </>
  )
}

function RunningBody({ run, graph }: { run: RunView; graph: GraphSummary | null }) {
  const { t } = useI18n()
  if (!graph) return <LoadingState />
  return (
    <Section title={t('inbox.sec.nodes')} testId="inbox-nodes">
      <ul className="inbox-lines">
        {nodeRows(run, graph).map((r) => {
          const started = r.durationMs !== undefined
          const glyph = nodeGlyph(r.status)
          return (
            <Line key={r.id} glyph={glyph === 'idle' ? undefined : <Glyph kind={glyph} />} name={r.id} muted={!started}>
              <span className="sr-only">{t(`status.node.${r.status}` as MessageKey)}</span>
              {r.waitsFor.length > 0 && <span className="mu">{t('inbox.waitsFor', { nodes: r.waitsFor.join(', ') })}</span>}
              {r.status === 'retrying' && r.attempt && <Pill tone="w" small>{t('inbox.retryOf', r.attempt)}</Pill>}
              {started && r.status !== 'waiting_human' && <span className="mono mu">{formatDuration(r.durationMs!)}</span>}
            </Line>
          )
        })}
      </ul>
    </Section>
  )
}

/** `blocked` is why deciding is off: the stream is lost, or the run cannot be read. */
function DecisionBar({ item, decision, blocked, focusNext, onDecided, onNext }: { item: InboxItem; decision?: string; blocked?: MessageKey; focusNext: boolean; onDecided: () => void; onNext?: () => void }) {
  const { t } = useI18n()
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const a = item.approval
  async function submit(approve: boolean) {
    if (!a) return
    setBusy(true)
    setError('')
    const failure = await decide(a.run_id, a.node_run_id, approve, comment)
    setBusy(false)
    // The decision is shown only when approval_decided arrives on the stream.
    if (failure) setError(failure.message)
    else onDecided()
  }
  if (decision) return <DecidedBar decision={decision} focusNext={focusNext} onNext={onNext} />
  return (
    <div className="inbox-bar" data-testid="inbox-decide">
      <input type="text" aria-label={t('inbox.reason')} placeholder={t('inbox.reasonPlaceholder')} value={comment} maxLength={2048} onChange={(e) => setComment(e.target.value)} />
      <button type="button" className="ib-btn bad" disabled={busy || blocked !== undefined} onClick={() => void submit(false)} data-testid="inbox-reject">{t('approval.reject')}</button>
      <button type="button" className="ib-btn pr" disabled={busy || blocked !== undefined} onClick={() => void submit(true)} data-testid="inbox-approve">{t('approval.approve')}</button>
      {blocked && <div className="mu inbox-bar-note">{t(blocked)}</div>}
      {error && <div className="err inbox-bar-note" role="alert">{error}</div>}
    </div>
  )
}

/**
 * The recorded decision. When the person decided in this detail, focus moves to Next so the
 * keyboard is not lost (the focused button was replaced); merely opening a decided item moves nothing.
 */
function DecidedBar({ decision, focusNext, onNext }: { decision: string; focusNext: boolean; onNext?: () => void }) {
  const { t } = useI18n()
  const nextRef = useRef<HTMLButtonElement>(null)
  // Also when the event beat the request's answer: focus moves once the request is known to be ours.
  useEffect(() => {
    if (focusNext) nextRef.current?.focus()
  }, [focusNext])
  return (
    <div className="inbox-bar" data-testid="inbox-decided">
      <span className="inbox-decided">
        <ApprovalPill decision={decision} />
        <span className="mu inbox-small">{t('inbox.decided')}</span>
      </span>
      <span className="inbox-bar-gap" />
      {onNext && <button ref={nextRef} type="button" className="ib-btn pr" onClick={onNext} data-testid="inbox-next">{t('inbox.next')}</button>}
    </div>
  )
}

/** How long "Copied" stays before the button reads "Copy summary" again. */
const COPIED_MS = 2000

/** `actions` sit before Open run: the Cancel control of a running run (ADR-0079). */
function OpenBar({ summary, onOpen, actions }: { summary: string; onOpen: () => void; actions?: ReactNode }) {
  const { t } = useI18n()
  const [copy, setCopy] = useState<'idle' | 'done' | 'failed'>('idle')
  useEffect(() => {
    if (copy !== 'done') return undefined
    const timer = setTimeout(() => setCopy('idle'), COPIED_MS)
    return () => clearTimeout(timer)
  }, [copy])
  async function copySummary() {
    try {
      await navigator.clipboard.writeText(summary)
      setCopy('done')
    } catch {
      setCopy('failed')
    }
  }
  return (
    <div className="inbox-bar">
      <button type="button" className="ib-btn ghost" onClick={() => void copySummary()} data-testid="inbox-copy">
        {copy === 'done' ? t('inbox.copied') : t('inbox.copySummary')}
      </button>
      {copy === 'failed' && <span className="err inbox-small" role="alert">{t('inbox.copyFailed')}</span>}
      <span className="inbox-bar-gap" />
      {actions}
      <button type="button" className="ib-btn pr" onClick={onOpen} data-testid="inbox-open-run">{t('approval.openRun')}</button>
    </div>
  )
}

export interface InboxDetailProps {
  item: InboxItem
  age: string
  onOpenRun: (id: string) => void
  /** Opens Settings at Recording, where a later run can be made resumable. */
  onOpenSettings?: () => void
  onDecided: () => void
  /** A resume was asked for or answered: the queue keeps this item meanwhile. */
  onResumeRequest?: (state: ResumeRequest) => void
  /** The decision as the run's events recorded it (approval_decided), once it arrives. */
  onSettled: (decision: string) => void
  /** Absent when no other item is left to move to. */
  onNext?: () => void
  /** Move focus to the headline when this item opens (after Next); `onFocused` then clears the request. */
  focusOnMount?: boolean
  onFocused?: () => void
  /** The person decided this approval on this screen (the request was accepted). */
  decidedHere?: boolean
}

export function InboxDetail({ item, age, onOpenRun, onOpenSettings, onResumeRequest, onDecided, onSettled, onNext, focusOnMount = false, onFocused, decidedHere = false }: InboxDetailProps) {
  const { t } = useI18n()
  const { run, graph, lost, notFound, unsupported, reconnect, resume, engineError } = useRunStream(item.runId)
  // A run that was resumed, here or elsewhere, keeps its row: follow it again.
  const kindBefore = useRef(item.kind)
  useEffect(() => {
    if (kindBefore.current === 'interrupted' && (item.kind === 'running' || item.kind === 'approval')) reconnect()
    kindBefore.current = item.kind
  }, [item.kind, reconnect])
  const unreadable = notFound || unsupported
  useConnectionReport('inbox-run', lost !== null)
  const { title, lede } = headline(item, run, t)
  const kind = t(`inbox.kind.${item.kind}` as MessageKey)
  const decision = item.approval ? nodeView(run, item.approval.node_id).approval?.decision : undefined
  useEffect(() => {
    if (decision) onSettled(decision)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [decision])
  const headingRef = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    if (!focusOnMount) return
    headingRef.current?.focus()
    onFocused?.()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  // Decided in this detail instance: only then does the recorded decision move focus and get announced.
  const [submitted, setSubmitted] = useState<string | null>(null)
  const decidedNow = submitted === item.key && decidedHere
  const announcement = decidedNow && decision ? `${t(decision === 'approved' ? 'status.approval.approved' : 'status.approval.rejected')}. ${t('inbox.decided')}` : ''
  return (
    <article className="inbox-item" data-testid="inbox-detail" data-kind={item.kind}>
      <div className="inbox-body">
        <header>
          <div className={`inbox-kind k-${item.kind}`}>
            <Glyph kind={KIND_GLYPH[item.kind]} />
            <span>{kind}</span>
            {age && <span className="mu">{age}</span>}
          </div>
          <h2 ref={headingRef} tabIndex={-1}><SafeText text={title} /></h2>
          {!unreadable && <p className="inbox-lede">{lede}</p>}
        </header>
        {unreadable ? (
          <p className="mu" data-testid={unsupported ? 'inbox-run-unsupported' : 'inbox-run-not-found'}>{t(unsupported ? 'run.unsupported' : 'run.notFound')}</p>
        ) : (
          <>
            {item.kind === 'approval' && <ApprovalBody item={item} run={run} graph={graph} />}
            {item.kind === 'failed' && <FailedBody run={run} />}
            {item.kind === 'interrupted' && <InterruptedBody run={run} />}
            {item.kind === 'running' && <RunningBody run={run} graph={graph} />}
            {/* On an approval it only keeps saying what a resume asked for here answered. */}
            <RunResume runId={item.runId} interrupted={item.kind !== 'approval' && run.status === 'interrupted'} availability={resume} engineError={engineError} look={RESUME_LOOK} onResumed={reconnect} onOpenSettings={onOpenSettings} onRequest={onResumeRequest} />
          </>
        )}
      </div>
      {/* Always mounted, so screen readers announce the decision when it is filled in. */}
      <span className="sr-only" role="status" data-testid="inbox-announce">{announcement}</span>
      {item.kind === 'approval' ? (
        <DecisionBar
          key={item.key}
          item={item}
          decision={decision}
          blocked={unreadable ? 'inbox.cannotDecide' : lost !== null ? 'approval.disabledLost' : undefined}
          focusNext={decidedNow}
          onDecided={() => {
            setSubmitted(item.key)
            onDecided()
          }}
          onNext={onNext}
        />
      ) : (
        <OpenBar
          summary={`${kind}: ${title}\n${lede}\n${item.graphId} · ${item.runId}`}
          onOpen={() => onOpenRun(item.runId)}
          actions={item.kind === 'running' && !unreadable && lost === null ? <RunCancel runId={item.runId} run={run} look={CANCEL_LOOK} /> : undefined}
        />
      )}
    </article>
  )
}
