import { useState } from 'react'
import { decide } from './api'
import type { UpstreamContext } from './approvalContext'
import type { BlastRadiusView } from './blastRadius'
import { BlastRadiusSummary } from './blastRadiusView'
import { ContextFileLines } from './contextFiles'
import { DiffFiles } from './diffView'
import { useI18n } from './i18n/context'
import { SafeText } from './safeText'
import { displayText } from './editor/valueText'
import { VerdictPill } from './status'
import { Button, KeyValue } from './ui/primitives'

// The approval box of a waiting human node (F2.10) and the upstream evidence beside it.
// Shared by the run inspector and the approvals screen.

/** Checks, changed files and recorded diffs of the nodes the gate depends on (F2.10), so the person decides with evidence at hand. */
function ApprovalContext({ items, onOpenNode }: { items: UpstreamContext[]; onOpenNode?: (nodeId: string) => void }) {
  const { t } = useI18n()
  if (items.length === 0) return null
  return (
    <div className="approval-context stack" data-testid="approval-context">
      <div className="lb">{t('approval.context.title')}</div>
      {items.map((u) => (
        <div className="stack" key={u.nodeId} data-testid="approval-upstream">
          <div className="row between">
            <b className="mono">{u.nodeId}</b>
            {onOpenNode && (
              <Button size="sm" onClick={() => onOpenNode(u.nodeId)}>
                {t('approval.context.open', { node: u.nodeId })}
              </Button>
            )}
          </div>
          <div className="row" data-testid="approval-check">
            <span className="mu">{t('approval.context.check')}:</span>
            {u.check ? (
              <>
                <VerdictPill verdict={u.check.verdict} />
                <span className="mono"><SafeText text={u.check.checkId} /></span>
                <span className="mu"><SafeText text={u.check.reason} /></span>
              </>
            ) : (
              <span className="mu">{t('approval.context.noCheck')}</span>
            )}
          </div>
          <div data-testid="approval-files">
            <span className="mu">{t('approval.context.files')}: </span>
            {u.files ? (
              <>
                <span className="mu">{t('approval.context.filesCount', { count: u.files.length })}</span>
                <ul className="mono">
                  <ContextFileLines files={u.files} outside={u.outside} line={(key, content) => <li key={key}>{content}</li>} />
                </ul>
                {u.incomplete && <div className="mu" data-testid="context-files-incomplete">{t('approval.context.incomplete')}</div>}
                {u.unlabelled && <div className="mu" data-testid="context-files-unlabelled">{t('approval.context.unlabelled')}</div>}
              </>
            ) : (
              <span className="mu">{t('approval.context.noFiles')}</span>
            )}
          </div>
          <div data-testid="approval-diff">
            <span className="mu">{t('approval.context.diff')}: </span>
            {u.diff ? <DiffFiles diff={u.diff} /> : <span className="mu">{t('approval.context.noDiff')}</span>}
          </div>
        </div>
      ))}
    </div>
  )
}

/** A context value of the request; a value the engine cut says so in words. */
export function ContextValue({ value, truncated = false }: { value: string; truncated?: boolean }) {
  const { t } = useI18n()
  return (
    <>
      <SafeText text={value} />
      {truncated && <span className="context-cut" data-testid="context-cut">{t('approval.context.cut')}</span>}
    </>
  )
}

/**
 * The prompt, recorded blast radius, context and Approve/Reject of a waiting human node; the
 * decision arrives as an event. The blast radius only adds attention (F3.9d FR7): the buttons
 * and the request they send are the same for every level.
 */
export function ApprovalBox({
  runId,
  nodeRunId,
  prompt,
  context,
  disabled = false,
  upstream = [],
  onOpenNode,
  blastRadius,
}: {
  runId: string
  nodeRunId: string
  prompt: string
  context: { name: string; value: string; truncated?: boolean }[]
  disabled?: boolean
  upstream?: UpstreamContext[]
  onOpenNode?: (nodeId: string) => void
  /** As recorded on the request; undefined renders "not computed". */
  blastRadius?: BlastRadiusView
}) {
  const { t } = useI18n()
  const [comment, setComment] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function submit(approve: boolean) {
    setBusy(true)
    setError('')
    const failure = await decide(runId, nodeRunId, approve, comment)
    // On success nothing is set here: the node leaves waiting_human when the
    // approval_decided event arrives on the stream.
    if (failure) setError(failure.message)
    setBusy(false)
  }
  return (
    <div className="approval" data-testid="approval-box">
      <div className="lb">{t('approval.needed')}</div>
      <div className="mu">{t('approval.reason')}</div>
      <p><SafeText text={prompt || t('approval.defaultPrompt')} /></p>
      <div className="stack" data-testid="approval-blast">
        <div className="lb">{t('blast.title')}</div>
        <BlastRadiusSummary value={blastRadius} />
      </div>
      <ApprovalContext items={upstream} onOpenNode={onOpenNode} />
      {context.length > 0 && <KeyValue rows={context.map((c) => ({ name: displayText(c.name), value: <ContextValue value={c.value} truncated={c.truncated} /> }))} />}
      <textarea aria-label={t('approval.comment')} placeholder={t('approval.commentPlaceholder')} value={comment} maxLength={2048} onChange={(e) => setComment(e.target.value)} />
      <div className="row">
        <Button variant="danger" disabled={busy || disabled} onClick={() => submit(false)}>
          {t('approval.reject')}
        </Button>
        <Button variant="primary" disabled={busy || disabled} onClick={() => submit(true)}>
          {t('approval.approve')}
        </Button>
      </div>
      {disabled && <div className="mu">{t('approval.disabledLost')}</div>}
      {error && <div className="err"><SafeText text={error} /></div>}
    </div>
  )
}
