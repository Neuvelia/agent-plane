import { useEffect, useId, useRef, useState } from 'react'
import type { MessageKey } from '../i18n'
import { useEngineBack } from '../engine'
import { useI18n } from '../i18n'
import type { RecordingPreference, RecordingSaveResult, RecordingSettings } from '../types'
import { Button } from '../ui/primitives'
import { Group, Row, Switch } from './parts'

/** Names typed by the person, split on spaces and commas; the main process validates them. */
export function parseNames(text: string): string[] {
  return text.split(/[\s,]+/).filter((n) => n !== '')
}

type Notice = { kind: 'saved' } | { kind: 'invalid'; name: string } | { kind: 'failed' }

/** What a save result tells the person. A thrown save is a failure, never "saved". */
export function noticeOf(result: RecordingSaveResult | null): Notice {
  if (!result) return { kind: 'failed' }
  if (result.ok) return { kind: 'saved' }
  return result.code === 'invalid' ? { kind: 'invalid', name: result.name ?? '' } : { kind: 'failed' }
}

/** The session line: the running engine keeps its flags until the app restarts (ADR-0023). */
export function sessionKey(s: RecordingSettings): MessageKey {
  if (s.active) return 'settings.values.sessionOn'
  // `missing` is also reported for the diffs switch, so it explains run values only when they are enabled.
  return s.enabled && s.missing.length > 0 ? 'settings.values.sessionMissing' : 'settings.values.sessionOff'
}

/** The session line of "Record file diffs" (ADR-0026): same restart rule and same names as run values. */
export function diffsSessionKey(s: RecordingSettings): MessageKey {
  if (s.diffsActive) return 'settings.diffs.sessionOn'
  return s.diffs && s.missing.length > 0 ? 'settings.diffs.sessionMissing' : 'settings.diffs.sessionOff'
}

/** The session line of "Keep full Shell logs" (ADR-0074, F3.5 requirement 10): same restart rule and same names. */
export function shellLogsSessionKey(s: RecordingSettings): MessageKey {
  if (s.shellLogsActive) return 'settings.shellLogs.sessionOn'
  return s.shellLogs && s.missing.length > 0 ? 'settings.shellLogs.sessionMissing' : 'settings.shellLogs.sessionOff'
}

/** True when the names typed differ from the saved list (order and spacing aside from parsing). */
export function namesDirty(draft: string, saved: readonly string[]): boolean {
  const typed = parseNames(draft)
  return typed.length !== saved.length || typed.some((n, i) => n !== saved[i])
}

/** The names field after a toggle saved: a draft equal to the names saved before follows the new saved list; any other draft stays as typed. */
export function draftAfterToggle(draft: string, before: readonly string[], saved: readonly string[]): string {
  return namesDirty(draft, before) ? draft : saved.join(' ')
}

/** The session line of "Make runs resumable" (F3.3a): same restart rule and same names. */
export function resumableSessionKey(s: RecordingSettings): MessageKey {
  if (s.resumableActive) return 'settings.resumable.sessionOn'
  return s.resumable && s.resumableSupported && s.missing.length > 0 ? 'settings.resumable.sessionMissing' : 'settings.resumable.sessionOff'
}

export interface Recording {
  current: RecordingSettings | null
  loadFailed: boolean
  /** The switch positions while their save is in flight. */
  pending: boolean | null
  pendingDiffs: boolean | null
  pendingShellLogs: boolean | null
  pendingResumable: boolean | null
  names: string
  setNames: (text: string) => void
  busy: boolean
  notice: Notice | null
  toggle: (enabled: boolean) => void
  toggleDiffs: (diffs: boolean) => void
  toggleShellLogs: (shellLogs: boolean) => void
  toggleResumable: (resumable: boolean) => void
  saveNames: () => void
}

/** The saved switches and names, as a save sends them. */
function preferenceOf(s: RecordingSettings): RecordingPreference {
  return { enabled: s.enabled, redactEnv: s.redactEnv, diffs: s.diffs, shellLogs: s.shellLogs, resumable: s.resumable }
}

// F2.3 E6 "Record run values" (ADR-0023), F2.10 "Record file diffs"
// (ADR-0026), F3.5 "Keep full Shell logs" (ADR-0074) and F3.3a "Make runs
// resumable" (ADR-0097), held by the main process. Each switch saves at once with the other switches and the saved
// names, and leaves an unsaved names draft as typed; the names row saves the
// draft with the saved switches. The state lives above the Settings panes, so a
// save in flight and a draft survive switching panes.
export function useRecording(): Recording {
  const [current, setCurrent] = useState<RecordingSettings | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [pending, setPending] = useState<boolean | null>(null)
  const [pendingDiffs, setPendingDiffs] = useState<boolean | null>(null)
  const [pendingShellLogs, setPendingShellLogs] = useState<boolean | null>(null)
  const [pendingResumable, setPendingResumable] = useState<boolean | null>(null)
  const [names, setNames] = useState('')
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<Notice | null>(null)
  const alive = useRef(true)

  useEffect(() => {
    alive.current = true
    window.tarmind
      .recordingSettings()
      .then((s) => {
        if (!alive.current) return
        setCurrent(s)
        setNames(s.redactEnv.join(' '))
      })
      .catch(() => alive.current && setLoadFailed(true))
    return () => {
      alive.current = false
    }
  }, [])
  // A restarted engine may record differently. Names being typed are not replaced.
  useEngineBack(() => void window.tarmind.recordingSettings().then((s) => alive.current && setCurrent(s), () => undefined))

  const save = async (next: RecordingPreference, onSaved: (saved: string[]) => void) => {
    setBusy(true)
    setNotice(null)
    const result = await window.tarmind.setRecordingSettings(next).catch(() => null)
    if (!alive.current) return
    if (result?.ok) {
      setCurrent((c) => (c ? { ...c, ...result.settings } : c))
      onSaved(result.settings.redactEnv)
    }
    setNotice(noticeOf(result))
    setPending(null)
    setPendingDiffs(null)
    setPendingShellLogs(null)
    setPendingResumable(null)
    setBusy(false)
  }

  // One switch changes; the others and the saved names are saved as they are.
  const saveSwitch = (change: Partial<RecordingPreference>) => {
    if (!current || busy) return
    const before = current.redactEnv
    const next = { ...preferenceOf(current), ...change }
    void save(next, (saved) => setNames((draft) => draftAfterToggle(draft, before, saved)))
  }
  const toggle = (enabled: boolean) => {
    if (!current || busy) return
    setPending(enabled)
    saveSwitch({ enabled })
  }
  const toggleDiffs = (diffs: boolean) => {
    if (!current || busy) return
    setPendingDiffs(diffs)
    saveSwitch({ diffs })
  }
  const toggleShellLogs = (shellLogs: boolean) => {
    if (!current || busy) return
    setPendingShellLogs(shellLogs)
    saveSwitch({ shellLogs })
  }
  const toggleResumable = (resumable: boolean) => {
    if (!current || busy) return
    setPendingResumable(resumable)
    saveSwitch({ resumable })
  }
  const saveNames = () => {
    if (!current || busy) return
    void save({ ...preferenceOf(current), redactEnv: parseNames(names) }, (saved) => setNames(saved.join(' ')))
  }
  return { current, loadFailed, pending, pendingDiffs, pendingShellLogs, pendingResumable, names, setNames, busy, notice, toggle, toggleDiffs, toggleShellLogs, toggleResumable, saveNames }
}

// ADR-0023: what is and is not hidden is stated next to the switch and is part
// of its description. While a save runs the controls are aria-disabled, not disabled, so keyboard
// focus stays on the control that was used; input before the first read is disabled.
export function RecordingGroup({ recording, ring, onRingEnd }: { recording: Recording; ring: number | null; onRingEnd: () => void }) {
  const { t } = useI18n()
  const switchId = useId()
  const hintId = useId()
  const warningId = useId()
  const namesId = useId()
  const namesHintId = useId()
  const diffsId = useId()
  const diffsHintId = useId()
  const diffsWarningId = useId()
  const shellLogsId = useId()
  const shellLogsHintId = useId()
  const shellLogsWarningId = useId()
  const resumableId = useId()
  const resumableHintId = useId()
  const resumableWarningId = useId()
  const { current, busy, names } = recording
  const resumableSupported = current?.resumableSupported ?? true
  const resumableChecked = resumableSupported && (recording.pendingResumable ?? current?.resumable ?? false)
  const checked = recording.pending ?? current?.enabled ?? false
  const diffsChecked = recording.pendingDiffs ?? current?.diffs ?? false
  const shellLogsChecked = recording.pendingShellLogs ?? current?.shellLogs ?? false
  const dirty = current ? namesDirty(names, current.redactEnv) : false
  return (
    <Group id="recording" title={t('settings.nav.recording')} description={t('settings.recording.desc')} ring={ring} onRingEnd={onRingEnd} footer={<RecordingFoot current={current} notice={recording.notice} />} testId="settings-values">
      {recording.loadFailed ? (
        <div className="st-row">
          <p className="err" role="alert" data-testid="values-load-failed">
            {t('settings.values.loadFailed')}
          </p>
        </div>
      ) : (
        <>
          <Row title={<label htmlFor={switchId}>{t('settings.values.record')}</label>} hint={t('settings.values.recordHint')} hintId={hintId} warning={t('settings.values.redactionWarning')} warningId={warningId}>
            <Switch id={switchId} checked={checked} disabled={!current} aria-disabled={busy || undefined} onChange={(e) => recording.toggle(e.target.checked)} aria-describedby={`${hintId} ${warningId}`} data-testid="values-record" />
          </Row>
          <Row title={<label htmlFor={namesId}>{t('settings.values.redactEnv')}</label>} hint={t('settings.values.redactEnvHint')} hintId={namesHintId}>
            <div className="st-names">
              <input id={namesId} value={names} disabled={!current} readOnly={busy} aria-describedby={namesHintId} onChange={(e) => recording.setNames(e.target.value)} placeholder="GITHUB_TOKEN" spellCheck={false} autoComplete="off" data-testid="values-redact-env" />
              <Button size="sm" onClick={recording.saveNames} disabled={!current} aria-disabled={busy || undefined} data-testid="values-save">
                {t('settings.values.save')}
              </Button>
            </div>
            {dirty && (
              <span className="st-unsaved" role="status" data-testid="values-unsaved">
                {t('settings.values.unsaved')}
              </span>
            )}
          </Row>
          <Row title={<label htmlFor={diffsId}>{t('settings.diffs.record')}</label>} hint={t('settings.diffs.recordHint')} hintId={diffsHintId} warning={t('settings.diffs.warning')} warningId={diffsWarningId} testId="settings-diffs">
            <Switch id={diffsId} checked={diffsChecked} disabled={!current} aria-disabled={busy || undefined} onChange={(e) => recording.toggleDiffs(e.target.checked)} aria-describedby={`${diffsHintId} ${diffsWarningId}`} data-testid="diffs-record" />
          </Row>
          <Row title={<label htmlFor={shellLogsId}>{t('settings.shellLogs.record')}</label>} hint={t('settings.shellLogs.recordHint')} hintId={shellLogsHintId} warning={t('settings.shellLogs.warning')} warningId={shellLogsWarningId} testId="settings-shell-logs">
            <Switch id={shellLogsId} checked={shellLogsChecked} disabled={!current} aria-disabled={busy || undefined} onChange={(e) => recording.toggleShellLogs(e.target.checked)} aria-describedby={`${shellLogsHintId} ${shellLogsWarningId}`} data-testid="shell-logs-record" />
          </Row>
          <Row title={<label htmlFor={resumableId}>{t('settings.resumable.record')}</label>} hint={t(resumableSupported ? 'settings.resumable.recordHint' : 'settings.resumable.unsupported')} hintId={resumableHintId} warning={t('settings.resumable.warning')} warningId={resumableWarningId} testId="settings-resumable">
            <Switch id={resumableId} checked={resumableChecked} disabled={!current || !resumableSupported} aria-disabled={busy || undefined} onChange={(e) => recording.toggleResumable(e.target.checked)} aria-describedby={`${resumableHintId} ${resumableWarningId}`} data-testid="resumable-record" />
          </Row>
        </>
      )}
    </Group>
  )
}

function RecordingFoot({ current, notice }: { current: RecordingSettings | null; notice: Notice | null }) {
  const { t } = useI18n()
  return (
    <div className="st-foot">
      {current && (
        <>
          <p role="status" data-testid="values-session">
            {t(sessionKey(current), { names: current.missing.join(', ') })}
          </p>
          <p role="status" data-testid="diffs-session">
            {t(diffsSessionKey(current), { names: current.missing.join(', ') })}
          </p>
          <p role="status" data-testid="shell-logs-session">
            {t(shellLogsSessionKey(current), { names: current.missing.join(', ') })}
          </p>
          <p role="status" data-testid="resumable-session">
            {t(resumableSessionKey(current), { names: current.missing.join(', ') })}
          </p>
        </>
      )}
      {notice?.kind === 'saved' && (
        <p className="st-notice" role="status" data-testid="values-saved">
          {t('settings.values.restart')}
        </p>
      )}
      {notice?.kind === 'invalid' && (
        <p className="st-notice err" role="alert" data-testid="values-invalid">
          {t('settings.values.invalid', { name: notice.name })}
        </p>
      )}
      {notice?.kind === 'failed' && (
        <p className="st-notice err" role="alert" data-testid="values-save-failed">
          {t('settings.values.saveFailed')}
        </p>
      )}
      <details className="st-more">
        <summary>{t('settings.values.more')}</summary>
        <div className="st-more-body">
          <p>{t('settings.values.explain')}</p>
          <p>{t('settings.values.redactEnvHelp')}</p>
        </div>
      </details>
    </div>
  )
}
