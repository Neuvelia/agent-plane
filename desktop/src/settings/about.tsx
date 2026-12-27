import { useEffect, useState } from 'react'
import { listRuns } from '../api'
import { copyDisplayed } from '../clipboard'
import { rowText, type CapabilityReport, type CapabilityView } from '../capabilities'
import { useI18n } from '../i18n/context'
import { Button } from '../ui/primitives'

/** Plain-text diagnostics: versions and tool statuses only. No paths, no environment, no run content. */
export function diagnosticsText(appVersion: string, report: CapabilityReport | null): string {
  const lines = [`app ${appVersion || 'unknown'}`]
  if (report) {
    lines.push(`engine ${report.engine.version} ${report.engine.os}/${report.engine.arch}`)
    for (const tool of report.tools) lines.push(`${tool.id} ${tool.status}${tool.version ? ` ${tool.version}` : ''}${tool.reason ? ` (${tool.reason})` : ''}`)
  }
  return lines.join('\n')
}

// `n` counts results: each one renders as a new keyed text node inside the live region,
// so a repeated identical result is an added node a screen reader announces again (#239).
type Copy = { result: 'idle' | 'copied' | 'failed'; n: number }

// Settings, About (F2.5f): versions from the app and the capability report, and
// the number of stored runs from the run list. Copy happens only on click.
export function AboutPane({ view: reported, lost = false }: { view: CapabilityView; lost?: boolean }) {
  const { t } = useI18n()
  // While the connection is lost the engine row and the diagnostics must not present the old report as current.
  const view: CapabilityView = lost ? { state: 'disconnected' } : reported
  const appVersion = typeof window.agentplane?.appVersion === 'string' ? window.agentplane.appVersion : ''
  const report = view.state === 'loaded' ? view.report : null
  const runs = useRunCount()
  const [copy, setCopy] = useState<Copy>({ result: 'idle', n: 0 })
  const doCopy = () => void copyDisplayed(diagnosticsText(appVersion, report)).then((ok) => setCopy((prev) => ({ result: ok ? 'copied' : 'failed', n: prev.n + 1 })))
  const git = report?.tools.find((tool) => tool.id === 'git')
  const gitStatus = git ? rowText(git).status : undefined
  const gitText = git?.status === 'available' && git.version ? git.version : gitStatus ? ('key' in gitStatus ? t(gitStatus.key) : gitStatus.raw) : view.state === 'loading' ? t('welcome.checking') : '—'
  const engine = report ? `${report.engine.version} · ${report.engine.os}/${report.engine.arch}` : view.state === 'loading' ? t('welcome.checking') : '—'
  return (
    <div className="st-body" data-testid="settings-about">
      <h1>{t('settings.about.title', { app: t('app.name') })}</h1>
      <p className="st-lede">{t('settings.about.local')}</p>
      <div className="st-list st-about">
        <div className="st-kv">
          <span className="k">{t('settings.about.app')}</span>
          <span className="v mono" data-testid="about-app">
            {appVersion || '—'}
          </span>
        </div>
        <div className="st-kv">
          <span className="k">{t('settings.about.engine')}</span>
          <span className="v mono" data-testid="about-engine">
            {engine}
          </span>
        </div>
        <div className="st-kv">
          <span className="k">{t('settings.about.git')}</span>
          <span className="v" data-testid="about-git">
            {gitText}
          </span>
        </div>
        <div className="st-kv">
          <span className="k">{t('settings.about.runs')}</span>
          <span className="v" data-testid="about-runs">
            {runs ?? '—'}
          </span>
        </div>
      </div>
      <div className="st-actions">
        <Button size="sm" onClick={doCopy} data-testid="about-copy">
          {t('settings.about.copy')}
        </Button>
        <span className={copy.result === 'failed' ? 'st-notice err' : 'st-notice mu'} role="status" aria-atomic="true" data-testid="about-copy-result">
          {copy.result !== 'idle' && <span key={copy.n}>{copy.result === 'copied' ? t('settings.about.copied') : t('settings.about.copyFailed')}</span>}
        </span>
      </div>
    </div>
  )
}

/** Stored runs, or undefined while unknown: a failed read is never shown as 0. */
function useRunCount(): number | undefined {
  const [count, setCount] = useState<number>()
  useEffect(() => {
    let alive = true
    listRuns()
      .then((runs) => alive && setCount(runs.length))
      .catch(() => undefined)
    return () => {
      alive = false
    }
  }, [])
  return count
}
