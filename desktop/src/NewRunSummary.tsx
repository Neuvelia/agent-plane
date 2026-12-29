import { useEffect, useRef, type ReactNode } from 'react'
import { GRAPH_CHANGED } from './newRunSession'
import { agentRefusal } from './agentRefusal'
import type { ApiFailure } from './api'
import { rowText, type CapabilityResult, type RowText } from './capabilities'
import { useI18n } from './i18n'
import { CheckRow } from './newRunCheckRow'
import { unlistedAgentNodes } from './newRunModel'
import { runSummary, shownVersion, type SummaryAdapter, type SummaryNode } from './runSummaryModel'
import { canStart, preflightState } from './preflight'
import { EnvLines } from './settings/agentRowConfig'
import { Glyph } from './ui/glyphs'
import type { useNewRun } from './useNewRun'

// F2.14 requirements 8, 10 and 11: the confirmation summary an Agent graph passes before it
// starts, and the engine's typed refusals of such a start (ADR-0060 decision 4). Only Start
// here sends POST /runs; Back returns to New run. Every fact comes from the engine, main or
// the graph file as last read, so the summary is the same after a refresh.

type Screen = ReturnType<typeof useNewRun>
type T = ReturnType<typeof useI18n>['t']

const word = (t: T, x: RowText['name'] | RowText['status']) => ('key' in x ? t(x.key) : x.raw)

const reportOf = (c: CapabilityResult | 'loading' | null) => (c && c !== 'loading' && c.kind === 'ok' ? c.report : null)

/** The engine's view of the adapter: its version when available, else its status word; unknown without a report row. */
function AdapterState({ adapter, checking }: { adapter: SummaryAdapter; checking: boolean }) {
  const { t } = useI18n()
  const version = shownVersion(adapter.tool)
  if (version) return <span className="tag">{t('welcome.version', { version })}</span>
  if (adapter.tool) return <span className="nr-sm-status" data-testid={`summary-status-${adapter.id}`}>{t('newrun.confirm.status', { status: word(t, rowText(adapter.tool).status) })}</span>
  return <span className="nr-sm-status">{t(checking ? 'newrun.confirm.reportChecking' : 'newrun.confirm.reportUnknown')}</span>
}

/** "Real CLI not yet verified" while the adapter's real-CLI criterion is open: a fact about the project, not this computer. */
function VerificationBadge({ adapter }: { adapter: SummaryAdapter }) {
  const { t } = useI18n()
  const v = adapter.verification
  if (v.kind === 'verified') return null
  return (
    <span className="nr-sm-badge" data-testid={`summary-unverified-${adapter.id}`}>
      <b>{t('newrun.confirm.unverified')}</b>
      <span className="nr-chk-d">{v.criterion ? t('newrun.confirm.unverifiedDetail', { criterion: v.criterion }) : t('newrun.confirm.unverifiedNoCriterion')}</span>
    </span>
  )
}

function AdapterEntry({ adapter, agentsRead, checking }: { adapter: SummaryAdapter; agentsRead: boolean; checking: boolean }) {
  const { t } = useI18n()
  const env = adapter.row?.env
  return (
    <li className="nr-sm-item" data-testid={`summary-adapter-${adapter.id}`}>
      <b>
        {word(t, adapter.name)} <AdapterState adapter={adapter} checking={checking} />
      </b>
      <VerificationBadge adapter={adapter} />
      <span className="nr-chk-d">{t('newrun.confirm.usedBy', { nodes: adapter.nodes.join(', ') })}</span>
      {adapter.row && env && env.length > 0 && <EnvLines row={adapter.row} />}
      {adapter.row && env?.length === 0 && <span className="nr-chk-d">{t('newrun.confirm.envNone')}</span>}
      {!adapter.row && <span className="nr-chk-d" data-testid={`summary-env-unknown-${adapter.id}`}>{t(agentsRead ? 'newrun.confirm.envNotInTable' : 'newrun.confirm.envUnknown')}</span>}
    </li>
  )
}

function NodeEntry({ node }: { node: SummaryNode }) {
  const { t } = useI18n()
  const where = node.listed ? t('newrun.confirm.workspaceListed', { label: node.listed.label }) : node.workspace === '' ? t('newrun.confirm.workspaceEmpty') : t('newrun.confirm.workspaceNotListed')
  return (
    <li className="nr-sm-item" data-testid={`summary-node-${node.node}`} data-isolation={node.isolation}>
      <b>
        <span className="mono">{node.node}</span>
        {node.adapters.map((a) => <span key={a} className="tag">{a}</span>)}
      </b>
      <span className="nr-chk-d">
        {t('newrun.confirm.workspace')}: {where}
      </span>
      {node.workspace !== '' && <span className="nr-chk-d mono">{node.workspace}</span>}
      <span className="nr-chk-d" data-testid={`summary-isolation-${node.node}`}>
        {t(node.isolation === 'worktree' ? 'newrun.confirm.isolation.worktree' : 'newrun.confirm.isolation.shared')}
      </span>
    </li>
  )
}

/** The summary in place of the preflight list: adapters, Agent nodes, `children`, then Back and Start. */
export function AgentSummary({ s, children }: { s: Screen; children?: ReactNode }) {
  const { t } = useI18n()
  const heading = useRef<HTMLHeadingElement>(null)
  // The summary replaces the list the person was reading: move focus to its heading.
  useEffect(() => heading.current?.focus(), [])
  const summary = runSummary(s.def, reportOf(s.capabilities), s.agents, s.repositories ?? [])
  // A list read again while the summary is open can drop a workspace's repository: Start waits, as on New run (requirement 9).
  const startable = !!s.graph && canStart(preflightState(s.validation)) && !s.busy && !s.saving && unlistedAgentNodes(s.def, s.repositories).length === 0
  return (
    <section className="nr-sm" aria-labelledby="nr-sm-title" data-testid="run-summary">
      <div>
        <h2 className="nr-head" id="nr-sm-title" tabIndex={-1} ref={heading}>
          {t('newrun.confirm.title')}
        </h2>
        <p className="nr-chk-d">{t('newrun.confirm.lede')}</p>
      </div>
      <h3 className="nr-label">{t('newrun.confirm.adapters')}</h3>
      <ul className="nr-chks">
        {summary.adapters.map((a) => (
          <AdapterEntry key={a.id} adapter={a} agentsRead={s.agents !== null} checking={s.capabilities === 'loading'} />
        ))}
      </ul>
      <h3 className="nr-label">{t('newrun.confirm.nodes')}</h3>
      <ul className="nr-chks">
        {summary.nodes.map((n) => (
          <NodeEntry key={n.node} node={n} />
        ))}
      </ul>
      {children}
      <div className="nr-go">
        <span className="nr-sum mu" role="status">
          {s.busy ? t('newrun.confirm.checking') : ''}
        </span>
        <button type="button" className="ib-btn" data-testid="summary-back" disabled={s.busy} onClick={s.back}>
          {t('newrun.confirm.back')}
        </button>
        <button type="button" className="ib-btn pr" data-testid="summary-start" disabled={!startable} onClick={s.run}>
          {t(s.busy ? 'newrun.confirm.checking' : 'newrun.confirm.start')}
        </button>
      </div>
    </section>
  )
}

/** A refused start as a preflight row: by its code when it is an Agent refusal, otherwise the engine's message. */
export function StartRefusalRow({ failure, fallbackTitle }: { failure: ApiFailure; fallbackTitle: string }) {
  const { t } = useI18n()
  const refusal = agentRefusal(failure)
  if (failure.code === GRAPH_CHANGED) return <CheckRow tone="bad" title={t('newrun.check.start.changed')} detail={t('newrun.check.start.changedFix')} testId="start-error" />
  if (!refusal) return <CheckRow tone="bad" title={fallbackTitle} detail={failure.message} testId="start-error" />
  const detail = (
    <>
      {refusal.nodes.length > 0 && (
        <span className="nr-sm-nodes" data-testid="refusal-nodes">
          {t('newrun.refusal.nodes')}{' '}
          {refusal.nodes.map((n) => (
            <span className="tag" key={n}>
              {n}
            </span>
          ))}
        </span>
      )}
      <span className="nr-chk-d" data-testid="refusal-remedy">
        {t(refusal.remedy)}
      </span>
      {refusal.showMessage && (
        <span className="nr-chk-d" data-testid="refusal-message">
          {failure.message}
        </span>
      )}
    </>
  )
  return (
    <li className="nr-chk" data-tone="bad" data-testid="start-refusal" data-code={refusal.code}>
      <span className="nr-chk-glyph">
        <Glyph kind="bad" />
      </span>
      <div role="alert">
        <b>{t(refusal.title)}</b>
        {detail}
      </div>
    </li>
  )
}
