import { useId } from 'react'
import { rowText, rowTone, statusOf, type CapabilityTool, type CapabilityView } from '../capabilities'
import { useI18n } from '../i18n'
import { useProfileNameField } from '../profileName'
import { THEME_CHOICES, useTheme, type ThemeChoice } from '../theme'
import { Button, SegmentedControl } from '../ui/primitives'
import { ConcurrencyNotices, ConcurrencyRow } from './execution'
import { Group, Row } from './parts'
import type { ExecutionSettingsState } from './useExecutionSettings'

/** The loop default of the engine (internal/domain/graph). */
const ENGINE_DEFAULTS = Object.freeze({ maxAttempts: 3 })

const THEME_LABEL = { system: 'theme.system', light: 'theme.light', dark: 'theme.dark' } as const satisfies Record<ThemeChoice, string>

interface Ring {
  ring: number | null
  onRingEnd: () => void
}

export function GeneralGroup({ ring, onRingEnd }: Ring) {
  const { t } = useI18n()
  const { choice: themeChoice, setChoice: setThemeChoice } = useTheme()
  const themes = THEME_CHOICES.map((c) => ({ value: c, label: t(THEME_LABEL[c]), testId: `settings-theme-${c}` }))
  return (
    <Group id="general" title={t('settings.nav.general')} description={t('settings.general.desc')} ring={ring} onRingEnd={onRingEnd} testId="settings-application">
      <ProfileNameRow />
      <Row title={t('settings.appearance')} hint={t('settings.appearanceHint')}>
        <SegmentedControl label={t('settings.appearance')} value={themeChoice} segments={themes} onChange={setThemeChoice} />
      </Row>
      {/* No folder preference exists and the renderer never sees paths. */}
      <Row title={t('settings.graphFolder')} hint={t('settings.graphFolderHint')} soon testId="settings-graph-folder">
        <Button size="sm" disabled aria-label={`${t('settings.change')}: ${t('settings.graphFolder')}`}>
          {t('settings.change')}
        </Button>
      </Row>
    </Group>
  )
}

/** F2.5h: the local profile name, saved as it is typed; clearing it returns the neutral "Local user". */
function ProfileNameRow() {
  const { t } = useI18n()
  const field = useProfileNameField()
  const id = useId()
  const hintId = useId()
  return (
    <Row title={<label htmlFor={id}>{t('settings.profileName')}</label>} hint={t('settings.profileNameHint')} hintId={hintId}>
      <div className="st-names">
        <input
          id={id}
          className="st-text"
          type="text"
          value={field.text}
          dir="auto"
          placeholder={t('profile.localUser')}
          autoComplete="off"
          spellCheck={false}
          aria-describedby={hintId}
          onChange={field.onChange}
          onBlur={field.onBlur}
          data-testid="settings-profile-name"
        />
      </div>
    </Row>
  )
}

// Execution defaults: the default max concurrency is main's setting passed to
// `tarmind serve` (F2.5i); the retry budget and workspace are graph fields
// and show today's values, read only.
export function ExecutionGroup({ view, execution, ring, onRingEnd }: Ring & { view: CapabilityView; execution: ExecutionSettingsState }) {
  const { t } = useI18n()
  return (
    <Group id="execution" title={t('settings.nav.execution')} description={t('settings.execution.desc')} ring={ring} onRingEnd={onRingEnd} footer={<ConcurrencyNotices execution={execution} />} testId="settings-execution">
      <ConcurrencyRow view={view} execution={execution} />
      <Row title={t('settings.retry')} hint={t('settings.retryHint')}>
        <span className="st-pill" data-testid="settings-retry">
          {t('settings.retryValue', { count: ENGINE_DEFAULTS.maxAttempts })}
        </span>
      </Row>
      <Row title={t('settings.workspace')} hint={t('settings.workspaceHint')} soon>
        <SegmentedControl
          label={t('settings.workspace')}
          value="shared"
          disabled
          segments={[
            { value: 'shared', label: t('settings.workspace.shared') },
            { value: 'worktree', label: t('settings.workspace.worktree') },
          ]}
        />
      </Row>
    </Group>
  )
}

const PILL: Record<string, string> = { ok: 'ok', bad: 'bad' }

/** The report's answer about protected test commands; an engine that does not report it shows no row. */
function ProtectedChecksRow({ tool }: { tool: CapabilityTool | undefined }) {
  const { t } = useI18n()
  if (!tool) return null
  const r = rowText(tool)
  const hint = r.still ? `${t(r.meaning)} ${t(r.still)}` : t(r.meaning)
  return (
    <Row title={'key' in r.name ? t(r.name.key) : r.name.raw} hint={hint} testId="settings-protected-checks">
      <span className={`st-pill ${PILL[rowTone(tool)] ?? ''}`} data-testid="protected-checks-status" data-status={tool.status}>
        {'key' in r.status ? t(r.status.key) : r.status.raw}
      </span>
    </Row>
  )
}

export function EngineGroup({ view, lost, ring, onRingEnd }: Ring & { view: CapabilityView; lost: boolean }) {
  const { t } = useI18n()
  // Any HTTP answer means the engine is reachable; an unreachable engine, or the
  // app reporting the connection lost since (`lost`), is "not connected".
  const state = lost || view.state === 'disconnected' ? 'bad' : view.state === 'loading' ? 'checking' : 'ok'
  const label = state === 'ok' ? t('settings.engine.connected') : state === 'checking' ? t('welcome.checking') : t('settings.engine.lost')
  return (
    <Group id="engine" title={t('settings.nav.engine')} ring={ring} onRingEnd={onRingEnd} testId="settings-engine">
      <Row title={t('settings.engine.status')} hint="tarmind serve · 127.0.0.1" hintMono>
        <span className={`st-pill ${state}`} data-testid="engine-status" data-state={state}>
          <span className="dot" aria-hidden="true" />
          {label}
        </span>
      </Row>
      {!lost && view.state === 'loaded' && <ProtectedChecksRow tool={statusOf(view.report, 'check_confinement')} />}
      <Row title={t('settings.engine.store')} hint={t('settings.engine.storeHint')} soon testId="settings-store">
        <Button size="sm" disabled aria-label={`${t('settings.engine.showFolder')}: ${t('settings.engine.store')}`}>
          {t('settings.engine.showFolder')}
        </Button>
      </Row>
    </Group>
  )
}
