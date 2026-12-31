import { Icon } from '../ui/icons'
import { useId, useState } from 'react'
import { reasonKey, rowText, rowTone, toolName, type CapabilityTool, type CapabilityView, type RowText, type RowTone } from '../capabilities'
import { formatDateTime } from '../i18n'
import { useI18n } from '../i18n'
import type { AgentRow } from '../types'
import { Button } from '../ui/primitives'
import { useEngine } from '../engine'
import { agentLines, agentsRunOn, canConnect, RESTART_TEXT, tableNotice, type AgentLine } from './agentConfig'
import { AgentRowConfig, ProgramOnly } from './agentRowConfig'
import { AgentRail, type RailItem, type RailTone } from './agentRail'
import type { AgentSettingsState } from './useAgentSettings'

export { agentRows } from './agentOrder'

// Settings, Agents (F2.5f, F2.14): one card per adapter of the engine's table
// (read by Electron main with `tarmind adapters --json`), joined with its
// row of the capability report, then the report's other agent rows. The
// status is always the engine's `Detect` result; the program, model and extra
// names are main's `agents.json` (no path or environment value reaches here).

// The tone comes from `rowTone`, the mapping Welcome uses too (F2.5f, D1).
const PILL: Record<RowTone, RailTone> = { ok: 'ok', warn: 'wn', off: 'nt', bad: 'bad' }

/** `agents` is main's agent settings (F2.14); without it the pane shows the report's rows only. */
export function AgentsPane({ view: reported, lost = false, onCheck, onRetry, agents, compact = false }: { compact?: boolean; view: CapabilityView; lost?: boolean; onCheck: () => void; onRetry: () => void; agents?: AgentSettingsState }) {
  const { t } = useI18n()
  const checkAllId = useId()
  // A report read before the connection was lost is out of date: show the disconnected card instead.
  const view: CapabilityView = lost ? { state: 'disconnected' } : reported
  const busy = view.state === 'loaded' && view.refreshing
  // Said once: where agents do not run, only a program chosen earlier is left to act on.
  const windows = view.state === 'loaded' && !agentsRunOn(view.report.engine.os)
  const lines = agentLines(agents?.settings ?? null, view.state === 'loaded' ? view.report : null)
  const [pick, setPick] = useState('')
  const picked = lines.find((l) => lineKey(l) === pick) ?? lines[0]
  const showRail = compact && !windows && !!picked
  const checkedAt = view.state === 'loaded' ? view.report.checked_at : ''
  const os = view.state === 'loaded' ? view.report.engine.os : ''
  // The popover has no notes under the list, so nothing for a button to point to.
  const noteId = compact ? '' : checkAllId
  const main = (
    <>
      {!compact && <h1 tabIndex={-1}>{t('settings.nav.agents')}</h1>}
      {windows ? (
        <p className="st-card-state" data-testid="agents-windows">
          {t('setup.agents.windows')}
        </p>
      ) : (
        !compact && <p className="st-lede">{t('settings.agents.lede')}</p>
      )}
      {agents && <AgentsNotices agents={agents} windows={windows} />}
      {view.state === 'loading' && (
        <p className="st-card-state mu" role="status" data-testid="agents-loading">
          {t('welcome.checking')}
        </p>
      )}
      {(view.state === 'failed' || view.state === 'disconnected') && (
        <div className="st-card-state bad" role="alert" data-testid={view.state === 'failed' ? 'agents-failed' : 'agents-disconnected'}>
          <span>{view.state === 'failed' ? t('welcome.failed', { status: view.status }) : t('welcome.disconnected')}</span>
          <Button size="sm" onClick={onRetry} data-testid="agents-retry">
            {t('state.retry')}
          </Button>
        </div>
      )}
      {(view.state === 'loaded' || lines.length > 0) && (
        <div className="st-agents" aria-busy={busy}>
          {busy && !compact && (
            <p className="mu st-note" role="status" data-testid="agents-refreshing">
              {t('welcome.refreshing')}
            </p>
          )}
          {windows && agents && lines.map((line) => line.config?.source === 'chosen' && <ChosenCard key={line.id} row={line.config} agents={agents} />)}
          {showRail && picked && (
            <div className="agent-panel" key={lineKey(picked)}>
              <AgentCard compact line={picked} agents={agents} checkAllId={noteId} checkedAt={checkedAt} os={os} busy={busy} onCheck={onCheck} />
            </div>
          )}
          {!windows && !compact && lines.map((line) => (
            <AgentCard key={lineKey(line)} line={line} agents={agents} checkAllId={noteId} checkedAt={checkedAt} os={os} busy={busy} onCheck={onCheck} />
          ))}
          {!windows && lines.length === 0 && <p className="mu">{t('settings.agents.none')}</p>}
        </div>
      )}
      {!windows && !compact && (
        <>
          <p className="st-note">{t('settings.agents.order')}</p>
          <p className="st-note" id={checkAllId}>
            {t('settings.agents.checkAll')}
          </p>
        </>
      )}
    </>
  )
  if (!compact) return <div className="st-body" data-testid="settings-agents">{main}</div>
  const items: RailItem[] = lines.map((l) => {
    const r = l.tool && rowText(l.tool)
    return { key: lineKey(l), id: l.id, name: word(t, nameOf(l.id, l.config)), tone: l.tool && r?.known ? PILL[rowTone(l.tool)] : 'nt', status: r ? word(t, r.status) : '' }
  })
  return (
    <div className={`st-body agent-pop${showRail ? ' railed' : ''}`} data-testid="settings-agents">
      {showRail && picked && <AgentRail items={items} selected={lineKey(picked)} onSelect={setPick} label={t('settings.nav.agents')} />}
      <div className={`agent-main${busy ? ' busy' : ''}`}>
        <div className="agent-scroll">{main}</div>
        {/* While the engine checks again the view is frozen and blurred behind a spinner. */}
        {busy && (
          <div className="agent-loading" role="status" aria-label={t('welcome.checking')} data-testid="agents-refreshing">
            <Icon name="running" size={28} />
          </div>
        )}
      </div>
    </div>
  )
}

/**
 * The pane's notices: main's view could not be read, the adapter table read
 * failed (spec Failure behavior) or is not read yet, agents.json
 * was ignored, a change waits for a restart, and the last restart's outcome.
 * One Restart engine action, enabled whenever main may restart the engine;
 * main refuses it while a run is active (ADR-0060 decision 6).
 */
function AgentsNotices({ agents, windows }: { agents: AgentSettingsState; windows: boolean }) {
  const { t } = useI18n()
  const { settings, restart } = agents
  const { down } = useEngine()
  const notice = settings && tableNotice(settings)
  // The "ignored file" notice asks to connect again, which is not possible here.
  const table = windows && notice === 'settings.agents.ignored' ? null : notice
  const offerRestart = !!settings && (settings.pending || settings.catalogue === 'failed')
  return (
    <div className="st-agents-notices">
      {agents.loadFailed && (
        <p className="st-card-state bad" role="alert" data-testid="agents-settings-failed">
          {t('settings.agents.loadFailed')}
        </p>
      )}
      {settings && table && (
        <p className={settings.catalogue === 'unread' ? 'st-card-state mu' : 'st-card-state bad'} role={settings.catalogue === 'unread' ? 'status' : 'alert'} data-testid={`agents-table-${settings.catalogue === 'ok' ? 'ignored' : settings.catalogue}`}>
          {t(table)}
        </p>
      )}
      {settings?.pending && (
        <p className="st-card-state" role="status" data-testid="agents-pending">
          {t(down ? 'settings.restart.stopped' : 'settings.agents.pending')}
        </p>
      )}
      {restart && (
        <p className={restart === 'applied' ? 'st-notice' : 'st-notice err'} role={restart === 'applied' ? 'status' : 'alert'} data-testid={`agents-restart-${restart}`}>
          {t(RESTART_TEXT[restart])}
        </p>
      )}
      {offerRestart && (
        <div className="st-actions">
          <Button size="sm" onClick={() => !agents.busy && agents.restartEngine()} aria-disabled={agents.busy || undefined} data-testid="agents-restart">
            {t('settings.agents.restart')}
          </Button>
          <span className="st-note">{t('settings.agents.restartHint')}</span>
        </div>
      )}
    </div>
  )
}

function ChosenCard({ row, agents }: { row: AgentRow; agents: AgentSettingsState }) {
  const { t } = useI18n()
  const headId = useId()
  return (
    <section className="st-agent" aria-labelledby={headId} data-testid={`agent-${row.id}`}>
      <div className="st-agent-head">
        <b id={headId}>{word(t, nameOf(row.id, row))}</b>
      </div>
      <div className="st-agent-body">
        <ProgramOnly row={row} agents={agents} describedBy={headId} />
      </div>
    </section>
  )
}

function word(t: ReturnType<typeof useI18n>['t'], x: RowText['name'] | RowText['status']): string {
  return 'key' in x ? t(x.key) : x.raw
}

/** The card's name: the catalogue's product name, else the table's display name, else the id as received. */
function nameOf(id: string, config: AgentRow | undefined): RowText['name'] {
  const known = toolName(id)
  return 'key' in known || !config ? known : { raw: config.display }
}

const lineKey = (line: AgentLine) => `${line.tool?.kind ?? 'agent_adapter'}:${line.id}`

interface CardProps { compact?: boolean; line: AgentLine; agents?: AgentSettingsState; checkAllId: string; checkedAt: string; os: string; busy: boolean; onCheck: () => void }

function AgentCard({ compact = false, line, agents, checkAllId, checkedAt, os, busy, onCheck }: CardProps) {
  const { t } = useI18n()
  // The id comes from the engine and may hold any character: not used in an element id.
  const headId = useId()
  const { tool, config } = line
  const name = word(t, nameOf(line.id, config))
  const connect = !!agents && canConnect(line, os)
  // Nothing was found and nothing is chosen: one sentence instead of the engine's explanation.
  const absent = !!agents && config?.source === 'none' && tool?.reason === 'no_binary_configured'
  return (
    <section className="st-agent" aria-labelledby={headId} data-testid={`agent-${line.id}`} data-status={tool?.status}>
      <div className={compact ? 'st-agent-head agent-head' : 'st-agent-head'}>
        {compact ? (
          <div className="agent-titles">
            <b id={headId}>{name}</b>
            {tool?.version && <span className="agent-ver">{t('welcome.version', { version: tool.version })}</span>}
          </div>
        ) : <b id={headId}>{name}</b>}
        {tool && <ToolHead compact={compact} tool={tool} hint={absent ? t('settings.agents.absent', { agent: name }) : ''} headId={headId} checkAllId={checkAllId} busy={busy} onCheck={onCheck} />}
      </div>
      <div className="st-agent-body">
        {tool && connect && <p className="st-found">{t('settings.agents.found', { agent: word(t, nameOf(line.id, config)) })}</p>}
        {tool && !connect && absent && !compact && <p>{t('settings.agents.absent', { agent: word(t, nameOf(line.id, config)) })}</p>}
        {tool && !connect && !absent && <ToolBody compact={compact} tool={tool} checkedAt={checkedAt} />}
        {config && agents && <AgentRowConfig row={config} agents={agents} describedBy={headId} connect={connect} />}
        {tool?.reason && <Technical reason={tool.reason} />}
      </div>
    </section>
  )
}

/** In the popover the status is only its glyph; `hint` (what to do when nothing was found) or the status word shows on hover. */
function ToolHead({ compact, tool, hint, headId, checkAllId, busy, onCheck }: { compact: boolean; tool: CapabilityTool; hint: string; headId: string; checkAllId: string; busy: boolean; onCheck: () => void }) {
  const { t } = useI18n()
  const r = rowText(tool)
  const tone = r.known ? PILL[rowTone(tool)] : 'nt'
  const status = word(t, r.status)
  return (
    <>
      {compact ? (
        <span className={`agent-state ${tone}`} role="img" aria-label={status} title={hint || status} data-testid={`agent-status-${tool.id}`}>
          <Icon name={r.glyph} size={16} />
        </span>
      ) : (
        <>
          <span className={`st-pl ${tone}`} data-testid={`agent-status-${tool.id}`}>
            <Icon name={r.glyph} size={12} />
            {status}
          </span>
          {tool.version && <span className="st-tg">{t('welcome.version', { version: tool.version })}</span>}
        </>
      )}
      <span className="st-sp" />
      {/* aria-disabled, not disabled, while checking: keyboard focus stays on the button. */}
      {compact ? (
        <Button size="sm" className={`agent-refresh${busy ? ' busy' : ''}`} onClick={() => !busy && onCheck()} aria-disabled={busy || undefined} aria-label={busy ? t('welcome.checking') : t('welcome.check')} title={t('welcome.check')} aria-describedby={checkAllId ? `${headId} ${checkAllId}` : headId} data-testid={`agent-check-${tool.id}`}>
          <Icon name="refresh" size={14} />
        </Button>
      ) : (
        <Button size="sm" onClick={() => !busy && onCheck()} aria-disabled={busy || undefined} aria-describedby={checkAllId ? `${headId} ${checkAllId}` : headId} data-testid={`agent-check-${tool.id}`}>
          {busy ? t('welcome.checking') : t('welcome.check')}
        </Button>
      )}
    </>
  )
}

/** The popover leaves out the sentence that says an agent is connected and the Codex sign-in note: the status pill already says it. */
function ToolBody({ compact, tool, checkedAt }: { compact: boolean; tool: CapabilityTool; checkedAt: string }) {
  const { t } = useI18n()
  const r = rowText(tool)
  const reason = tool.reason ? reasonKey(tool.reason) : undefined
  return (
    <>
      {tool.reason === 'found_on_path' ? <p className="st-found">{t(r.meaning)}</p> : !(compact && tool.status === 'available') && <p>{t(r.meaning)}</p>}
      {reason && <p>{t(reason)}</p>}
      {tool.reason === 'probe_failed' && <p>{t('settings.agents.standalone')}</p>}
      {tool.status === 'available' && <AvailableChecks checkedAt={formatDateTime(checkedAt)} codex={tool.id === 'codex' && !compact} />}
      {r.still && <p className="st-note">{t(r.still)}</p>}
    </>
  )
}

/** The engine's reason code, for whoever asks for help: never on the card itself. */
function Technical({ reason }: { reason: string }) {
  const { t } = useI18n()
  return (
    <details className="st-more">
      <summary>{t('settings.agents.technical')}</summary>
      <div className="st-more-body">
        <p>{t('welcome.reason', { reason })}</p>
      </div>
    </details>
  )
}

// "available" means the engine's probe passed every step, so the three checks
// the design lists are facts of that status, not guesses.
function AvailableChecks({ checkedAt, codex }: { checkedAt: string; codex: boolean }) {
  const { t } = useI18n()
  return (
    <>
      <div className="st-kv">
        <span className="k">{t('settings.agents.lastChecked')}</span>
        <span className="v">{checkedAt}</span>
      </div>
      <ul className="st-checks">
        {(['settings.agents.check.exists', 'settings.agents.check.version', 'settings.agents.check.flags'] as const).map((k) => (
          <li key={k}>
            <Icon name="check" size={12} color="var(--ok)" />
            <b>{t(k)}</b>
          </li>
        ))}
      </ul>
      {codex && <p className="st-note">{t('settings.agents.signIn')}</p>}
    </>
  )
}
