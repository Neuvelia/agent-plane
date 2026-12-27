import { useId, useState } from 'react'
import { useI18n } from '../i18n/context'
import type { AgentRow } from '../types'
import { Button } from '../ui/primitives'
import { FAILURE_TEXT, missingKeys } from './agentConfig'
import { namesDirty } from './recording'
import { draftKey, type AgentSettingsState, type DraftField } from './useAgentSettings'

// One adapter's settings inside its Agents card (F2.14 requirements 1, 5 and 6,
// ADR-0062 decision 7). The program is chosen in main's native dialog: the row
// shows only its base name and where it comes from. Environment names show only
// whether they are set; no value is ever on screen.

export function AgentRowConfig({ row, agents, describedBy, connect = false }: { row: AgentRow; agents: AgentSettingsState; describedBy: string; connect?: boolean }) {
  const { t } = useI18n()
  const notice = agents.rowNotice?.id === row.id ? agents.rowNotice : null
  return (
    <div className="st-agent-config" data-testid={`agent-config-${row.id}`}>
      <ProgramLine row={row} agents={agents} describedBy={describedBy} connect={connect} />
      {row.invalid && (
        <p className="err" role="alert" data-testid={`agent-invalid-${row.id}`}>
          {t('settings.agents.rowInvalid')}
        </p>
      )}
      {row.option && <ModelLine row={row} agents={agents} />}
      {/* Only for a connected agent: main asks the login shell for no other one (ADR-0080). */}
      {row.file && !agents.settings?.pending && <MissingKey row={row} />}
      <Advanced row={row} agents={agents} />
      {notice && (
        <p className="st-notice err" role="alert" data-testid={`agent-notice-${row.id}`}>
          {t(FAILURE_TEXT[notice.action][notice.failure])}
        </p>
      )}
    </div>
  )
}

function MissingKey({ row }: { row: AgentRow }) {
  const { t } = useI18n()
  const missing = missingKeys(row)
  if (missing.length === 0) return null
  const names = missing.map((any) => any.join(` ${t('settings.agents.or')} `)).join(', ')
  return (
    <p className="st-missing" data-testid={`agent-missing-${row.id}`}>
      {t('settings.agents.missingKey', { names })}
    </p>
  )
}

/** Extra names and the list of variables, closed unless an unsaved draft is inside. */
function Advanced({ row, agents }: { row: AgentRow; agents: AgentSettingsState }) {
  const { t } = useI18n()
  const draft = agents.drafts[draftKey(row.id, 'names')]
  const [open, setOpen] = useState(draft !== undefined && namesDirty(draft, row.extraNames))
  return (
    <details className="st-more st-adv" open={open} onToggle={(e) => setOpen(e.currentTarget.open)} data-testid={`agent-advanced-${row.id}`}>
      <summary>{t('settings.agents.advanced')}</summary>
      <div className="st-more-body">
        <NamesLine row={row} agents={agents} />
        <EnvLines row={row} />
      </div>
    </details>
  )
}

/** The row where agents do not run: the chosen program and Disconnect, nothing that invites to connect. */
export function ProgramOnly({ row, agents, describedBy }: { row: AgentRow; agents: AgentSettingsState; describedBy: string }) {
  const { t } = useI18n()
  const notice = agents.rowNotice?.id === row.id ? agents.rowNotice : null
  return (
    <div className="st-agent-config" data-testid={`agent-config-${row.id}`}>
      <ProgramLine row={row} agents={agents} describedBy={describedBy} connect={false} canChoose={false} />
      {notice && (
        <p className="st-notice err" role="alert" data-testid={`agent-notice-${row.id}`}>
          {t(FAILURE_TEXT[notice.action][notice.failure])}
        </p>
      )}
    </div>
  )
}

function ProgramLine({ row, agents, describedBy, connect, canChoose = true }: { row: AgentRow; agents: AgentSettingsState; describedBy: string; connect: boolean; canChoose?: boolean }) {
  const { t } = useI18n()
  const busy = agents.busy || undefined
  return (
    <div className="st-agent-field">
      <span className="k">{t('settings.agents.program')}</span>
      <span className="v">
        {row.file ? (
          <span className="mono" data-testid={`agent-file-${row.id}`}>
            {row.file}
          </span>
        ) : (
          <span className="mu" data-testid={`agent-file-${row.id}`}>
            {t('settings.agents.programNone')}
          </span>
        )}
        {row.source === 'env_fallback' && (
          <span className="st-tg" data-testid={`agent-fallback-${row.id}`}>
            {t('settings.agents.fromCodexEnv')}
          </span>
        )}
      </span>
      {connect && (
        <Button size="sm" variant="primary" onClick={() => !agents.busy && agents.connectFound(row.id)} aria-disabled={busy} aria-describedby={describedBy} data-testid={`agent-connect-${row.id}`}>
          {t('settings.agents.connect')}
        </Button>
      )}
      {canChoose && (
        <Button size="sm" onClick={() => !agents.busy && agents.chooseBinary(row.id)} aria-disabled={busy} aria-describedby={describedBy} data-testid={`agent-choose-${row.id}`}>
          {row.source === 'chosen' ? t('settings.agents.change') : t('settings.agents.choose')}
        </Button>
      )}
      {row.source === 'chosen' && (
        <Button size="sm" onClick={() => !agents.busy && agents.clearBinary(row.id)} aria-disabled={busy} aria-describedby={describedBy} data-testid={`agent-clear-${row.id}`}>
          {t('settings.agents.clear')}
        </Button>
      )}
    </div>
  )
}

/** A field's text: the unsaved draft the hook keeps above the panes, else main's saved value. */
function fieldText(agents: AgentSettingsState, id: string, field: DraftField, saved: string): [string, (text: string) => void] {
  return [agents.drafts[draftKey(id, field)] ?? saved, (text) => agents.setDraft(id, field, text)]
}

function ModelLine({ row, agents }: { row: AgentRow; agents: AgentSettingsState }) {
  const { t } = useI18n()
  const id = useId()
  const hintId = useId()
  const [draft, setDraft] = fieldText(agents, row.id, 'model', row.model ?? '')
  return (
    <div className="st-agent-field">
      <label className="k" htmlFor={id}>
        {t('settings.agents.model')}
      </label>
      <div className="v st-names">
        <input id={id} value={draft} readOnly={agents.busy} aria-describedby={hintId} onChange={(e) => setDraft(e.target.value)} placeholder={row.option?.placeholder} spellCheck={false} autoComplete="off" data-testid={`agent-model-${row.id}`} />
        <Button size="sm" onClick={() => !agents.busy && agents.saveModel(row.id, draft)} aria-disabled={agents.busy || undefined} data-testid={`agent-model-save-${row.id}`}>
          {t('settings.values.save')}
        </Button>
      </div>
      <span id={hintId} className="st-agent-hint">
        {t('settings.agents.modelHint')}
      </span>
    </div>
  )
}

function NamesLine({ row, agents }: { row: AgentRow; agents: AgentSettingsState }) {
  const { t } = useI18n()
  const id = useId()
  const hintId = useId()
  const [draft, setDraft] = fieldText(agents, row.id, 'names', row.extraNames.join(' '))
  return (
    <div className="st-agent-field">
      <label className="k" htmlFor={id}>
        {t('settings.agents.extraNames')}
      </label>
      <div className="v st-names">
        <input id={id} value={draft} readOnly={agents.busy} aria-describedby={hintId} onChange={(e) => setDraft(e.target.value)} placeholder="OPENAI_API_KEY" spellCheck={false} autoComplete="off" data-testid={`agent-names-${row.id}`} />
        <Button size="sm" onClick={() => !agents.busy && agents.saveNames(row.id, draft)} aria-disabled={agents.busy || undefined} data-testid={`agent-names-save-${row.id}`}>
          {t('settings.values.save')}
        </Button>
      </div>
      {namesDirty(draft, row.extraNames) && (
        <span className="st-unsaved" role="status" data-testid={`agent-names-unsaved-${row.id}`}>
          {t('settings.values.unsaved')}
        </span>
      )}
      <span id={hintId} className="st-agent-hint">
        {t('settings.agents.extraNamesHint')}
      </span>
    </div>
  )
}

/** ADR-0062 decision 7: for each agent environment name only "set" or "not set" (with the login shell's failure, ADR-0080), and the remedies when one is not. */
export function EnvLines({ row }: { row: AgentRow }) {
  const { t } = useI18n()
  if (row.env.length === 0) return null
  const unset = row.env.some((e) => !e.set)
  return (
    <div className="st-agent-env">
      <span className="k">{t('settings.agents.env')}</span>
      <ul className="st-env" data-testid={`agent-env-${row.id}`}>
        {row.env.map((e) => (
          <li key={e.name} data-set={e.set}>
            <span className="mono">{e.name}</span>
            <span className={e.set ? 'st-env-set' : 'st-env-unset'}>
              <span aria-hidden="true">{e.set ? '✓' : '○'} </span>
              {e.set ? t('settings.agents.env.set') : t('settings.agents.env.notSet')}
            </span>
            {!e.set && e.reason && (
              <span className="st-env-reason" data-testid={`agent-env-reason-${row.id}-${e.name}`}>
                {t(`settings.agents.env.reason.${e.reason}`)}
              </span>
            )}
          </li>
        ))}
      </ul>
      {unset && (
        <details className="st-more" data-testid={`agent-env-help-${row.id}`}>
          <summary>{t('settings.agents.env.how')}</summary>
          <div className="st-more-body">
            <p>{t('settings.agents.env.explain')}</p>
            <p>{t('settings.agents.env.macos')}</p>
            <p>{t('settings.agents.env.linux')}</p>
          </div>
        </details>
      )}
    </div>
  )
}
