import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import type { CapabilityResult } from './capabilities'
import { CONCURRENCY_ABOVE_LIMIT, concurrencyBounds, shownConcurrency } from './concurrency'
import { useI18n } from './i18n'
import { PermissionsPanel } from './permissionsView'
import { agentWorkspace, graphShape, hasPending, headline, inputFields, preflightChecks, tally, unlistedAgentNodes, type Check, type Tone } from './newRunModel'
import { canStart, preflightState } from './preflight'
import type { ChosenGraph, Diagnostic, RecentGraph } from './types'
import { Icon } from './ui/icons'
import { Glyph, type GlyphKind } from './ui/glyphs'
import type { GraphSource } from './newRunPorts'
import { SettledPick } from './settledPick'
import { CheckRow } from './newRunCheckRow'
import { blockingRowId, RepositoryRows } from './NewRunRepositories'
import { AgentSummary, StartRefusalRow } from './NewRunSummary'
import { useNewRun } from './useNewRun'
import { usePermissions, type Permissions } from './usePermissions'
import type { Definition } from './editor/types'

// F2.5e: New run with preflight (Tarmind canvas, artboard "New run with preflight").
// Left: the graph, its declared inputs and the run options. Right: the preflight,
// which reacts to every choice on the left, and the one primary action.

const SEVERITY_GLYPH: Record<string, GlyphKind> = { error: 'bad', warning: 'warn' }

export function NewRun({ onStarted, initialGraph }: { onStarted: (runId: string) => void; initialGraph?: ChosenGraph }) {
  const { t } = useI18n()
  const s = useNewRun(initialGraph, onStarted)
  // While a run is starting, or its confirmation summary is open, the choices on the left stay as they are.
  const locked = s.busy || s.reviewing
  const permissions = usePermissions(s.disconnected || !s.graph || !s.hash ? null : { grant: s.graph.grant, hash: s.hash }, s.recheck)
  return (
    <div className="nr">
      <section className="nr-form" aria-label={t('newrun.setup')}>
        <h1>{t('config.title')}</h1>
        <GraphGroup graph={s.graph} source={s.source} recent={s.recent} def={s.def} locked={locked} pickError={s.pickError} cut={s.disconnected === true} onRecent={s.chooseRecent} onFile={s.chooseFile} />
        <InputsGroup chosen={!!s.graph} loading={s.validating} def={s.def} values={s.values} onChange={s.setValue} />
        <OptionsGroup def={s.def} capabilities={s.capabilities} concurrency={s.concurrency} locked={locked} onStep={s.stepConcurrency} />
      </section>
      {s.reviewing && agentWorkspace(s.def).agents > 0 ? (
        <aside className="nr-pre" aria-label={t('newrun.confirm.title')} data-testid="preflight-card">
          <AgentSummary s={s}>
            <PermissionsPanel view={permissions.view} retry={permissions.retry} />
          </AgentSummary>
          <ul className="nr-chks">{s.startError && <StartRefusalRow failure={s.startError} fallbackTitle={t('newrun.check.start.failed')} />}</ul>
        </aside>
      ) : (
        <Preflight s={s} permissions={permissions} />
      )}
    </div>
  )
}

function Group({ title, lede, children }: { title: string; lede: string; children: ReactNode }) {
  return (
    <div className="nr-grp">
      <h2>{title}</h2>
      <p className="nr-lede">{lede}</p>
      {children}
    </div>
  )
}

const windowTimers = { set: (run: () => void, ms: number) => window.setTimeout(run, ms), clear: (h: unknown) => window.clearTimeout(h as number) }

/**
 * Picks from the recent list: a click or Space opens the graph at once; an arrow key
 * selects it and opens it only once the selection rests (SettledPick). Returns the
 * id shown as selected while it waits, and the handlers for each radio.
 */
function useRecentPicks(source: GraphSource | null, locked: boolean, onRecent: (r: RecentGraph) => void) {
  const [waiting, setWaiting] = useState<string | null>(null)
  const arrow = useRef(false)
  const open = useRef(onRecent)
  open.current = onRecent
  const [picker] = useState(() => new SettledPick<RecentGraph>((r) => open.current(r), (r) => setWaiting(r?.id ?? null), windowTimers))
  useEffect(() => () => picker.cancel(), [picker])
  // A run is being started: the graph cannot change, so a waiting selection is dropped.
  useEffect(() => {
    if (locked) picker.cancel()
  }, [locked, picker])
  const onKeyDown = (e: KeyboardEvent) => {
    arrow.current = e.key.startsWith('Arrow')
  }
  const pick = (r: RecentGraph | null) => {
    const byArrow = arrow.current
    arrow.current = false
    // Back on the graph already chosen (or the chosen file): nothing to open.
    if (!r || (source?.kind === 'recent' && source.id === r.id)) return picker.cancel()
    if (byArrow) picker.later(r)
    else picker.now(r)
  }
  return { waiting, onKeyDown, pick }
}

// While a run is being started the graph cannot change (`locked`).
function GraphGroup({ graph, source, recent, def, locked, pickError, cut, onRecent, onFile }: { graph: ChosenGraph | null; source: GraphSource | null; recent: RecentGraph[]; def: Definition | null; locked: boolean; pickError: string | null; cut: boolean; onRecent: (r: RecentGraph) => void; onFile: () => void }) {
  const { t } = useI18n()
  // A graph that has to be chosen again is not shown as chosen, so picking it does something.
  const { waiting, onKeyDown, pick } = useRecentPicks(cut ? null : source, locked, onRecent)
  const shape = def ? graphShape(def) : null
  const sub = shape ? t('newrun.graph.shape', { count: shape.nodes, types: shape.types.join(', ') }) : undefined
  const fileChosen = !cut && graph !== null && source?.kind === 'file'
  return (
    <Group title={t('newrun.graph')} lede={t(!graph && recent.length === 0 ? 'newrun.graph.none' : 'newrun.graph.lede')}>
      <div className="nr-opts" role="radiogroup" aria-label={t('newrun.graph')}>
        {fileChosen && <GraphOption name={graph.label} tag={t('newrun.graph.tag.file')} sub={sub} checked={waiting === null} disabled={locked} onKeyDown={onKeyDown} onPick={() => pick(null)} />}
        {recent.map((r) => {
          const on = !cut && source?.kind === 'recent' && source.id === r.id
          const checked = waiting === null ? on : waiting === r.id
          return <GraphOption key={r.id} name={on && graph ? graph.label : r.label} tag={t('newrun.graph.tag.recent')} sub={on ? sub : undefined} checked={checked} disabled={locked} onKeyDown={onKeyDown} onPick={() => pick(r)} />
        })}
      </div>
      {cut && graph && (
        <p className="nr-err" role="alert" data-testid="graph-cut">
          {t('newrun.graph.cut', { label: graph.label })}
        </p>
      )}
      {pickError && (
        <p className="nr-err" role="alert" data-testid="pick-error">
          {t('newrun.graph.pickFailed', { message: pickError })}
        </p>
      )}
      <div className="nr-choose">
        <button type="button" className="ib-btn" data-testid="choose" disabled={locked} onClick={onFile}>
          <Icon name="projects" />
          {t('newrun.graph.choose')}
        </button>
      </div>
    </Group>
  )
}

function GraphOption({ name, tag, sub, checked, disabled, onKeyDown, onPick }: { name: string; tag: string; sub?: string; checked: boolean; disabled: boolean; onKeyDown: (e: KeyboardEvent) => void; onPick: () => void }) {
  return (
    <label className="nr-opt">
      <input type="radio" name="nr-graph" checked={checked} disabled={disabled} onKeyDown={onKeyDown} onChange={onPick} />
      <span className="nr-opt-text">
        <span className="nr-opt-name" data-testid={checked ? 'graph-label' : undefined}>{name}</span>
        {sub && <span className="nr-opt-sub">{sub}</span>}
      </span>
      <span className="nr-opt-tag">{tag}</span>
    </label>
  )
}

function InputsGroup({ chosen, loading, def, values, onChange }: { chosen: boolean; loading: boolean; def: Definition | null; values: Readonly<Record<string, string>>; onChange: (name: string, value: string) => void }) {
  const { t } = useI18n()
  const fields = inputFields(def)
  const empty = !chosen ? 'newrun.inputs.noGraph' : loading ? 'newrun.inputs.loading' : !def ? 'newrun.inputs.unreadable' : fields.length === 0 ? 'newrun.inputs.none' : null
  return (
    <Group title={t('newrun.inputs')} lede={t(empty ?? 'newrun.inputs.lede')}>
      {fields.map((f) => {
        const id = `nr-in-${f.name}`
        const hint = [t(f.required ? 'newrun.inputs.required' : 'newrun.inputs.optional'), f.type, ...(f.targets.length ? [t('newrun.inputs.passedTo', { nodes: f.targets.join(', ') })] : []), ...(!f.required && f.neededBy.length ? [t('newrun.inputs.neededBy', { nodes: f.neededBy.join(', ') })] : [])].join(' · ')
        return (
          <div className="nr-fld" key={f.name}>
            <label htmlFor={id}>{f.name}</label>
            <input id={id} type="text" value={values[f.name] ?? ''} onChange={(e) => onChange(f.name, e.target.value)} aria-describedby={`${id}-hint`} aria-required={f.required || undefined} data-testid="run-input" />
            <span className="nr-hint" id={`${id}-hint`}>{hint}</span>
          </div>
        )
      })}
    </Group>
  )
}

// Max concurrency is set per run (ADR-0064): a stepper from 1 to the engine's limit, starting at
// the engine default, disabled while the capability report gives no usable value (a dash).
// The Agent workspace is decided (#210): the graph file is the contract, no per-run override.
// The switch is read-only and shows what the file declares.
export function OptionsGroup({ def, capabilities, concurrency, locked, onStep }: { def: Definition | null; capabilities: CapabilityResult | 'loading' | null; concurrency: number | null; locked: boolean; onStep: (delta: 1 | -1) => void }) {
  const { t } = useI18n()
  const { agents, isolated } = agentWorkspace(def)
  const worktree = agents > 0 && isolated === agents
  return (
    <Group title={t('newrun.options')} lede={t('newrun.options.lede')}>
      <div className="nr-sets">
        <ConcurrencyStepper capabilities={capabilities} concurrency={concurrency} locked={locked} onStep={onStep} />
        <div className="nr-set">
          <div className="nr-set-text">
            <b id="nr-ws">{t('newrun.options.workspace')}</b>
            <span>{t('newrun.options.workspaceDetail')}</span>
          </div>
          <div className="nr-seg" role="group" aria-labelledby="nr-ws">
            <button type="button" aria-pressed={!worktree} disabled>
              {t('newrun.options.shared')}
            </button>
            <button type="button" aria-pressed={worktree} disabled>
              {t('newrun.options.worktree')}
            </button>
          </div>
        </div>
      </div>
    </Group>
  )
}

function ConcurrencyStepper({ capabilities, concurrency, locked, onStep }: { capabilities: CapabilityResult | 'loading' | null; concurrency: number | null; locked: boolean; onStep: (delta: 1 | -1) => void }) {
  const { t } = useI18n()
  const bounds = concurrencyBounds(capabilities)
  const shown = shownConcurrency(concurrency, bounds)
  const detail = bounds ? t('newrun.options.concurrencyRange', { default: bounds.default, limit: bounds.limit }) : t('newrun.options.concurrencyDetail')
  return (
    <div className="nr-set">
      <div className="nr-set-text">
        <b id="nr-conc">{t('newrun.options.concurrency')}</b>
        <span data-testid="nr-conc-detail">{detail}</span>
      </div>
      <div className="nr-step" role="group" aria-labelledby="nr-conc">
        <button type="button" aria-label={t('newrun.options.decrease')} data-testid="nr-conc-down" disabled={shown === null || locked || shown <= 1} onClick={() => onStep(-1)}>
          −
        </button>
        <span className="mono" aria-live="polite">
          <span aria-hidden={shown === null ? 'true' : undefined} data-testid="nr-conc-value">
            {shown ?? '—'}
          </span>
          <span className="sr-only">{t(shown !== null && shown !== bounds?.default ? 'newrun.options.runValue' : 'newrun.options.engineValue')}</span>
        </span>
        <button type="button" aria-label={t('newrun.options.increase')} data-testid="nr-conc-up" disabled={shown === null || locked || bounds === null || shown >= bounds.limit} onClick={() => onStep(1)}>
          +
        </button>
      </div>
    </div>
  )
}

function DiagnosticRow({ d }: { d: Diagnostic }) {
  const { t } = useI18n()
  const word = d.severity === 'error' || d.severity === 'warning' ? t(`config.severity.${d.severity}`) : t('config.severity.info')
  return (
    <li className="nr-chk nr-diag" data-testid="diagnostic">
      <span className="nr-chk-glyph">
        <Glyph kind={SEVERITY_GLYPH[d.severity] ?? 'idle'} />
      </span>
      <div>
        <b>
          <span className="sr-only">{word}: </span>
          <span className="mono">{d.code}</span>
          {d.location?.node_id && <span className="tag">{d.location.node_id}</span>}
        </b>
        <span className="nr-chk-d">{d.message}</span>
        {d.suggestion && <span className="nr-chk-d">{d.suggestion}</span>}
      </div>
    </li>
  )
}

function checkDetail(t: ReturnType<typeof useI18n>['t'], c: Check): ReactNode {
  if (!c.detail) return undefined
  return 'raw' in c.detail ? c.detail.raw : t(c.detail.key, c.detail.params)
}

// "Ready" is not said while the engine's permissions answer is awaited, when the
// file changed on disk or when a refusal is predicted. It informs: Run stays as the checks leave it.
function withPermissions(head: ReturnType<typeof headline>, permissions: Permissions): { head: ReturnType<typeof headline>; note?: 'changed' | 'predicted' } {
  if (head.key !== 'newrun.head.ready' && head.key !== 'newrun.head.warnings') return { head }
  if (permissions.pending) return { head: { key: 'newrun.head.checking' } }
  if (permissions.view?.kind === 'changed') return { head: { key: 'newrun.head.changed' }, note: 'changed' }
  const count = permissions.view?.kind === 'ready' ? permissions.view.blockers.length : 0
  return count === 0 ? { head } : { head: { key: 'newrun.head.predicted', params: { count } }, note: 'predicted' }
}

function Preflight({ s, permissions }: { s: ReturnType<typeof useNewRun>; permissions: Permissions }) {
  const { t } = useI18n()
  const facts = { chosen: !!s.graph, validating: s.validating, validation: s.validation, validationError: s.validationError, def: s.def, capabilities: s.capabilities, values: s.values }
  const checks = preflightChecks(facts)
  const diagnostics = s.validation?.diagnostics ?? []
  const counts = tally(checks, diagnostics)
  const state = preflightState(s.validation)
  const checked = headline(state, facts, counts.warnings, diagnostics.filter((d) => d.severity === 'error').length)
  const { head, note } = withPermissions(checked, permissions)
  const summary = [t('newrun.summary.passed', { count: counts.passed }), ...(counts.warnings ? [t('newrun.summary.warnings', { count: counts.warnings })] : []), ...(counts.failed ? [t('newrun.summary.failed', { count: counts.failed })] : [])].join(', ')
  const graphCheck = checks[0]!
  const pending = hasPending(s.def, s.pending)
  // An Agent graph opens its confirmation summary; only Start there sends the run (F2.14 requirement 11).
  const agents = agentWorkspace(s.def).agents > 0
  // An Agent workspace that is empty or not in the repository list blocks Start (F2.14 requirement 9).
  const blockedBy = blockingRowId(unlistedAgentNodes(s.def, s.repositories), s.repositories !== null)
  return (
    <aside className="nr-pre" aria-label={t('newrun.preflight')} data-testid="preflight-card">
      <div>
        <h2 className="nr-label">{t('newrun.preflight')}</h2>
        <p className="nr-head" data-testid="preflight-status" data-state={!s.graph ? 'none' : (note ?? state)} role="status">
          {t(head.key, head.params)}
        </p>
      </div>
      <ul className="nr-chks">
        <CheckRow tone={graphCheck.tone} title={t(graphCheck.title)} detail={checkDetail(t, graphCheck)} testId={s.validating ? 'validating' : 'check-graph'} />
        {diagnostics.map((d, i) => (
          <DiagnosticRow key={i} d={d} />
        ))}
        {checks.slice(1).map((c) => (
          <CheckRow key={c.id} tone={c.tone} title={t(c.title, c.titleParams)} detail={checkDetail(t, c)} mono={!!c.detail && 'raw' in c.detail && c.detail.mono} testId={`check-${c.id}`} />
        ))}
        <RepositoryRows s={s} />
        {s.startError && <StartRefusalRow failure={s.startError} fallbackTitle={t(s.startError.code === CONCURRENCY_ABOVE_LIMIT ? 'newrun.check.start.concurrency' : 'newrun.check.start.failed')} />}
        {s.startError?.diagnostics.map((d, i) => (
          <DiagnosticRow key={`start-${i}`} d={d} />
        ))}
      </ul>
      <PermissionsPanel view={permissions.view} retry={permissions.retry} />
      <div className="nr-go">
        <span className="nr-sum mu">{s.graph && !s.validating ? summary : ''}</span>
        <button type="button" className="ib-btn pr" data-testid="run" disabled={!s.graph || !canStart(state) || s.busy || s.saving || pending || blockedBy !== undefined} aria-describedby={pending ? 'nr-repo-pending' : blockedBy} onClick={agents ? s.review : s.run}>
          {t('newrun.run')}
        </button>
      </div>
    </aside>
  )
}
