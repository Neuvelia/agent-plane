import { useState } from 'react'
import { canOpen, checkOutputArtifactsOf, listedNotice, logArtifactsOf, readNotice, stateOf, STATE_TAGS } from '../artifacts'
import { useI18n } from '../i18n'
import { SafeText } from '../safeText'
import type { ArtifactRead, RunArtifact } from '../types'
import { useRunArtifacts } from '../useRunArtifacts'
import { Section } from './parts'

// The full log of a Shell step (F3.5 requirement 8, ADR-0074): the stored
// artifacts the engine lists for the step, each with its state, and the first
// MiB of one on request through main's dedicated read. The text is untrusted
// run output and is rendered as text only. A missing or damaged file is a
// state of its card, never an error of the run.

export interface FullLogProps {
  runId: string
  nodeId: string
  /** The selected attempt; undefined shows every log of the node. */
  attemptId?: string
  /** Changes when the step may have recorded a log; the list is then read again. */
  revision: string
}

export function FullLog({ runId, nodeId, attemptId, revision }: FullLogProps) {
  const { t } = useI18n()
  const load = useRunArtifacts(runId, revision)
  return (
    <Section title={t('ri.fullLog.title')} testId="full-log">
      {load.kind === 'loading' && <p className="ri-p small mu">{t('ri.fullLog.loading')}</p>}
      {load.kind === 'failed' && (
        <p className="ri-p small mu" data-testid="full-log-list-failed">
          {t('ri.fullLog.listFailed')}
        </p>
      )}
      {load.kind === 'ready' && <ArtifactList list={logArtifactsOf(load.list, nodeId, attemptId)} runId={runId} />}
    </Section>
  )
}

/**
 * The stored output of a step's test command checks (F3.5a). Only a run started
 * with --keep-check-output has any, so without one nothing is shown.
 */
export function CheckOutput({ runId, nodeId, attemptId, revision }: FullLogProps) {
  const { t } = useI18n()
  const load = useRunArtifacts(runId, revision)
  const list = load.kind === 'ready' ? checkOutputArtifactsOf(load.list, nodeId, attemptId) : []
  if (list.length === 0) return null
  return (
    <Section title={t('ri.checkOutput.title')} testId="check-output">
      <ArtifactList list={list} runId={runId} />
    </Section>
  )
}

function ArtifactList({ list, runId }: { list: RunArtifact[]; runId: string }) {
  const { t } = useI18n()
  if (list.length === 0)
    return (
      <p className="ri-p small mu" data-testid="full-log-none">
        {t('ri.fullLog.none')}
      </p>
    )
  return (
    <div className="ri-stack">
      {list.map((a) => (
        <ArtifactCard key={a.sequence} artifact={a} runId={runId} />
      ))}
    </div>
  )
}

function ArtifactFacts({ artifact }: { artifact: RunArtifact }) {
  const { t } = useI18n()
  const state = stateOf(artifact)
  const tag = STATE_TAGS[state]
  return (
    <div className="ri-row">
      <span className="v mono">{artifact.stream || artifact.type}</span>
      <span className="mono mu">{t('ri.fullLog.size', { count: artifact.size_bytes })}</span>
      <span className={`ri-tag ${tag.tone}`} data-testid="full-log-state" data-state={state}>
        {t(tag.key)}
      </span>
      {artifact.truncated && <span className="ri-tag mu">{t('ri.fullLog.truncated', { count: artifact.omitted_bytes })}</span>}
      {artifact.type === 'test_output' && !artifact.attempt_id && <span className="ri-tag mu">{t('ri.checkOutput.beforeAttempts')}</span>}
      {artifact.redactions_applied && <span className="ri-tag mu">{t('ri.fullLog.redacted')}</span>}
    </div>
  )
}

function ArtifactCard({ artifact, runId }: { artifact: RunArtifact; runId: string }) {
  const { t } = useI18n()
  const [read, setRead] = useState<ArtifactRead | 'reading' | null>(null)
  const notice = listedNotice(artifact)
  const open = async () => {
    if (!artifact.artifact_id || read === 'reading') return
    setRead('reading')
    const result = await window.tarmind.readArtifact(runId, artifact.artifact_id).catch((): ArtifactRead => ({ state: 'unavailable', status: 0 }))
    setRead(result)
  }
  return (
    <div className="ri-card" data-testid="full-log-artifact">
      <ArtifactFacts artifact={artifact} />
      {notice && (
        <div className="ri-row mu" data-testid="full-log-notice">
          {t(notice)}
        </div>
      )}
      {canOpen(artifact) && (read === null || (read !== 'reading' && read.state === 'unavailable')) && (
        <div className="ri-row">
          <button type="button" className="btn sm" onClick={open} data-testid="full-log-open">
            {t('ri.fullLog.open')}
          </button>
        </div>
      )}
      {read !== null && <ReadResult read={read} />}
    </div>
  )
}

function ReadResult({ read }: { read: ArtifactRead | 'reading' }) {
  const { t } = useI18n()
  if (read === 'reading')
    return (
      <div className="ri-row mu" role="status">
        {t('ri.fullLog.reading')}
      </div>
    )
  if (read.state !== 'available')
    return (
      <div className="ri-row mu" role="status" data-testid="full-log-read-notice" data-state={read.state}>
        {t(readNotice(read.state))}
      </div>
    )
  return (
    <>
      {read.truncated && (
        <div className="ri-row mu" data-testid="full-log-preview">
          {t('ri.fullLog.preview', { shown: read.shownBytes, total: read.sizeBytes })}
        </div>
      )}
      <pre className="ri-code plain ri-log" data-testid="full-log-text" tabIndex={0} aria-label={t('ri.fullLog.title')}>
        <SafeText text={read.text || t('ri.fullLog.empty')} />
      </pre>
    </>
  )
}
