import { useLayoutEffect, useRef } from 'react'
import { useI18n } from '../i18n'
import { Button } from './primitives'

export interface EngineNoticeProps {
  busy: boolean
  failed: boolean
  /** A graph is open in the editor: main registers its file again at the restart (#505). */
  graphOpen: boolean
  onRestart: () => void
}

/** Above every screen while the engine is stopped (F2.5 requirement 11). */
export function EngineNotice({ busy, failed, graphOpen, onRestart }: EngineNoticeProps) {
  const { t } = useI18n()
  const ref = useRef<HTMLDivElement>(null)
  // When the notice goes while it holds the focus, the focus goes to the content, not to nowhere.
  useLayoutEffect(() => {
    const notice = ref.current
    return () => {
      if (notice?.contains(document.activeElement)) queueMicrotask(() => document.getElementById('content')?.focus({ preventScroll: true }))
    }
  }, [])
  return (
    <div ref={ref} className="engine-notice" data-testid="engine-notice">
      <div className="engine-notice-text" role="alert">
        <p>
          <b>{t('engine.stopped.title')}</b> {t('engine.stopped.body')} {t('engine.stopped.command')}
          {graphOpen && ` ${t('engine.stopped.graph')}`}
        </p>
        {failed && <p data-testid="engine-restart-failed">{t('engine.restartFailed')}</p>}
      </div>
      {/* aria-disabled, not disabled: the focus stays on the button while it restarts. */}
      <Button variant="primary" size="sm" aria-disabled={busy || undefined} onClick={() => !busy && onRestart()} data-testid="engine-restart">
        {t(busy ? 'engine.restarting' : 'engine.restart')}
      </Button>
    </div>
  )
}
