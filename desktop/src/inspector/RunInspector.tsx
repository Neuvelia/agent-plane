import { syncHeaderHeight } from '../ui/headerHeight'
import { useMemo, useState } from 'react'
import { Icon } from '../ui/icons'
import { copyDisplayed } from '../clipboard'
import { useConnectionReport } from '../connection'
import { useRunStream } from '../hooks'
import { formatDateTime } from '../i18n'
import { useI18n } from '../i18n'
import { RunCancel, type RunCancelLook } from '../RunCancel'
import { RunExport, exportBlock } from '../RunExport'
import { RunResume } from '../RunResume'
import { InspectorBody } from './Body'
import { Check, Cross, Spinner } from './glyphs'
import { clock, runAdapter, runDuration, steps, verdict, type Verdict } from './model'
import './inspector.css'

// Run inspector, revised (F2.5g, ADR-0072): the run told as a story. Verdict
// and next action first, one timeline of what happened with attempts nested,
// then the selected moment in the order it happened. Run state comes only from
// the reduced events (useRunStream); selection and tabs are view state.

export interface RunInspectorProps {
  runId: string
  onBack: () => void
  returnToSource?: { label: string; onSelect: () => void }
  /** Run again…: opens New run, where the person picks the graph and inputs. */
  onRunAgain?: () => void
  /** "Open a graph…": opens the editor's file chooser (the run holds no grant to its file). */
  onOpenEditor?: () => void
  /** Opens Settings at Recording, from the Data tab of a run without recorded values (F2.7). */
  onOpenSettings?: () => void
}

const CANCEL_LOOK: RunCancelLook = { danger: 'btn danger hit', plain: 'btn hit' }
const RESUME_LOOK = { primary: 'btn pr hit', plain: 'btn hit' }

function VerdictIcon({ tone }: { tone: Verdict['tone'] }) {
  return (
    <span className={`ic ${tone}`} aria-hidden="true">
      {tone === 'bad' ? (
        <Cross size={18} stroke="currentColor" />
      ) : tone === 'run' ? (
        <Spinner size={16} />
      ) : tone === 'ok' ? (
        <Check size={18} stroke="currentColor" />
      ) : tone === 'warn' ? (
        <svg width="14" height="14" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M6 1 11 6 6 11 1 6z" fill="currentColor" />
        </svg>
      ) : (
        <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true">
          <circle cx="12" cy="12" r="8" />
          <path d="M12 8v4.5M12 15.5v.1" />
        </svg>
      )}
    </span>
  )
}

function CopyId({ id }: { id: string }) {
  const { t } = useI18n()
  const [done, setDone] = useState<'idle' | 'ok' | 'fail'>('idle')
  const short = id.slice(0, 8)
  return (
    <button
      type="button"
      className="ri-id hit"
      title={t('ri.copyId')}
      aria-label={t('ri.copyIdLabel', { id: short })}
      data-testid="run-id"
      onClick={async () => setDone((await copyDisplayed(id)) ? 'ok' : 'fail')}
      onBlur={() => setDone('idle')}
    >
      {short}
      {done === 'ok' ? (
        <Check size={14} stroke="currentColor" />
      ) : (
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <rect x="8" y="8" width="12" height="12" rx="2" />
          <path d="M16 8V4H4v12h4" />
        </svg>
      )}
      <span className="sr-only" role="status">
        {done === 'ok' ? t('ri.copied') : done === 'fail' ? t('ri.copyFailed') : ''}
      </span>
    </button>
  )
}

export function RunInspector({ runId, onBack, returnToSource, onRunAgain, onOpenEditor, onOpenSettings }: RunInspectorProps) {
  const { t } = useI18n()
  const { run, graph, yaml, following, notFound, unsupported, lost, reconnect, resume, engineError } = useRunStream(runId)
  const list = useMemo(() => steps(run, graph), [run, graph])
  useConnectionReport('run', lost !== null)
  const v = verdict(run, list, lost !== null)
  const active = run.status === 'running' && lost === null

  const bar = (
    <header ref={syncHeaderHeight} className="ri-bar">
      <nav className="ri-crumb" aria-label={t('ri.breadcrumb')}>
        {returnToSource && (
          <button type="button" className="ri-return" onClick={returnToSource.onSelect} aria-label={returnToSource.label} title={returnToSource.label} data-testid="run-return">
            <Icon name="back" />
          </button>
        )}
        <button type="button" className="ri-link" onClick={onBack} data-testid="run-back">
          {t('nav.runs')}
        </button>
        <span className="mu" aria-hidden="true">
          /
        </span>
        <span className="ri-name">{run.graphId ?? t('ri.run')}</span>
        {!notFound && !unsupported && <CopyId id={runId} />}
      </nav>
      {!notFound && !unsupported && (
        <div className="ri-actions">
          <RunExport runId={runId} block={exportBlock(run, lost)} className="btn hit" />
          {active ? (
            <RunCancel runId={runId} run={run} look={CANCEL_LOOK} />
          ) : (
            <>
              <button type="button" className="btn hit" onClick={onOpenEditor} data-testid="run-open-editor">
                {t('ri.openEditor')}
              </button>
              <button type="button" className="btn pr hit" onClick={onRunAgain} data-testid="run-again">
                <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
                  <path d="M3 1.8v8.4L10 6z" fill="currentColor" />
                </svg>
                {t('ri.runAgain')}
              </button>
            </>
          )}
        </div>
      )}
    </header>
  )

  if (notFound || unsupported)
    return (
      <section className="ri">
        {bar}
        <div className="ri-empty empty-state" data-testid={unsupported ? 'run-unsupported' : 'run-not-found'}>
          {t(unsupported ? 'run.unsupported' : 'run.notFound')}
        </div>
      </section>
    )

  const duration = clock(runDuration(run))
  const adapter = runAdapter(run)

  return (
    <section className="ri" data-testid="run-inspector" data-status={run.status}>
      {bar}
      {lost && (
        <div className="ri-lost" role="alert" data-testid="connection-lost">
          <span>{t('run.lostBanner', { message: t(lost === 'storage' ? 'run.lost.storage' : 'run.lost.connection') })}</span>
          <button type="button" className="btn sm" onClick={reconnect}>
            {t('run.reconnect')}
          </button>
        </div>
      )}
      <section className="ri-verdict" aria-label={t('ri.result')} data-testid="ri-verdict" data-tone={v.tone}>
        <VerdictIcon tone={v.tone} />
        <div className="ri-vtx" key={`${v.title.key}:${JSON.stringify(v.title.params)}`} role={v.tone === 'run' || v.tone === 'warn' ? 'status' : undefined} aria-live={v.tone === 'run' || v.tone === 'warn' ? 'polite' : undefined}>
          <h1 data-testid="run-status" data-run-status={lost ? 'lost' : run.status}>
            {t(v.title.key, v.title.params)}
          </h1>
          {v.why && (
            <p className="ri-why">
              {t(v.why.key, v.why.params)}
              {v.code && (
                <>
                  {' '}
                  <code data-testid="ri-why-code">{v.code}</code>
                </>
              )}
            </p>
          )}
          <div className="ri-meta">
            {run.startedAt && (
              <span>
                {t('ri.meta.started')} <b>{formatDateTime(run.startedAt)}</b>
              </span>
            )}
            {duration && (
              <span>
                {t(active ? 'ri.meta.running' : 'ri.meta.took')} <b className="mono">{duration}</b>
              </span>
            )}
            {adapter && (
              <span>
                {t('ri.meta.agent')} <b className="mono">{adapter}</b>
              </span>
            )}
            {following && active && <span className="ri-live">{t('status.live')}</span>}
          </div>
        </div>
      </section>
      <RunResume runId={runId} interrupted={run.status === 'interrupted'} availability={resume} engineError={engineError} look={RESUME_LOOK} onResumed={reconnect} onOpenSettings={onOpenSettings} />
      <InspectorBody run={run} graph={graph} yaml={yaml} lost={lost !== null} onOpenSettings={onOpenSettings} />
    </section>
  )
}
