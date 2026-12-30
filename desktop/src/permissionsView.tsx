import { useId } from 'react'
import { useI18n } from './i18n'
import { isDirty, type DocState } from './editor/doc'
import { declaringSteps, NOT_DECLARED, type Blocker, type CheckConfinement, type NodePermissions, type Permission, type PermissionsReady } from './permissionsModel'
import { plainDiagnostic } from './diagnosticText'
import { checkLines, heldWord, modeWord, permissionName, requestNote, requestWords, sourceWord, stateWord, type Word } from './permissionsText'
import { SafeText } from './safeText'
import { Button } from './ui/primitives'
import type { Permissions, PermissionsView } from './usePermissions'

// F3.9c (ADR-0039): the requested permissions, read-only, in the inspector and
// before a run. It informs: nothing here asks for confirmation or blocks Run.
// Paths, command names and secret names are untrusted graph text.

function useWord() {
  const { t } = useI18n()
  return (w: Word) => ('key' in w ? t(w.key) : <SafeText text={w.raw} />)
}

function Values({ values }: { values: string[] }) {
  return values.map((v, i) => (
    <span className="tag perm-value" key={i}>
      <SafeText text={v} />
    </span>
  ))
}

/** One permission. An undeclared one has no source, and no state that would matter. */
function PermissionRow({ permission: p, nodeType, mode, source }: { permission: Permission; nodeType: string; mode: string; source?: string }) {
  const { t } = useI18n()
  const word = useWord()
  const request = requestWords(p, mode, nodeType)
  const held = heldWord(p, mode)
  const note = requestNote(p, nodeType)
  const declared = p.request !== NOT_DECLARED
  return (
    <div className="perm-row" data-testid={`permission-${p.name}`}>
      <dt>{word(permissionName(p.name, nodeType))}</dt>
      <dd>
        <span className={declared ? undefined : 'mu'}>
          {word(request.word)} <Values values={request.values} />
        </span>
        {note && <span className="perm-meta">{word(note)}</span>}
        {declared && (
          <span className="perm-meta">
            {source !== undefined && (
              <>
                {t('permissions.sourceLabel')} {word(sourceWord(source))} ·{' '}
              </>
            )}
            {t('permissions.stateLabel')} {word(stateWord(p.state))}
            {held && <> · {word(held)}</>}
          </span>
        )}
      </dd>
    </div>
  )
}

/** What the step's test command is held to: who asks, where it stands, one line per limit. */
function StepCheck({ check }: { check: CheckConfinement }) {
  const { t } = useI18n()
  const { asked, state, limits, note } = checkLines(check)
  return (
    <div className="perm-check" data-testid="permission-check" data-held={check.held}>
      <b>{t('permissions.check.title')}</b>
      <p>{t(asked)}</p>
      <p>{t(state)}</p>
      <ul>
        {limits.map((key) => (
          <li key={key}>{t(key)}</li>
        ))}
      </ul>
      {note && <p className="perm-meta">{t(note)}</p>}
    </div>
  )
}

/** One step's permissions, secret names, protected test command and warnings. */
function StepPermissions({ node, mode, sources }: { node: NodePermissions; mode: string; sources?: Record<string, string> }) {
  const { t } = useI18n()
  if (node.permissions.length === 0) return <p className="perm-note">{t('permissions.none')}</p>
  return (
    <>
      <dl className="perm-list">
        {node.permissions.map((p) => (
          <PermissionRow key={p.name} permission={p} nodeType={node.type} mode={mode} source={sources?.[p.name]} />
        ))}
      </dl>
      {node.check && <StepCheck check={node.check} />}
      {node.secrets.length > 0 && (
        <p className="perm-note" data-testid="permission-secrets">
          {t('permissions.secrets')} <Values values={node.secrets} />
        </p>
      )}
      {node.warnings?.map((w, i) => (
        <p className="perm-note perm-warn" key={i} data-testid="permission-warning">
          {t('permissions.warning')} <SafeText text={w.message} />
        </p>
      ))}
    </>
  )
}

/** A line for the states that have no report, with a retry where asking again can help; without `retry` there is no button. */
function Unread({ view, retry }: { view: Exclude<PermissionsView, PermissionsReady> | { kind: 'unsaved' }; retry?: () => void }) {
  const { t } = useI18n()
  return (
    <>
      <p className="mu perm-note" role="status" data-testid="permissions-unread">
        {t(`permissions.${view.kind}`)}
      </p>
      {retry && (view.kind === 'failed' || view.kind === 'changed') && (
        <div>
          <Button size="sm" onClick={retry} data-testid="permissions-retry">
            {t('permissions.retry')}
          </Button>
        </div>
      )}
    </>
  )
}

function NodeReportView({ report, nodeId }: { report: PermissionsReady; nodeId: string }) {
  const { t } = useI18n()
  const word = useWord()
  const node = report.report.nodes.find((n) => n.id === nodeId)
  if (!node) return null
  const blockers = report.blockers.filter((b) => b.node === nodeId)
  return (
    <>
      {node.permissions.length > 0 && (
        <p className="mu perm-note">
          {word(modeWord(report.report.mode))} {t('permissions.editInYaml')}
        </p>
      )}
      <StepPermissions node={node} mode={report.report.mode} sources={report.sources[nodeId] ?? {}} />
      {blockers.length > 0 && (
        <div className="perm-blockers" data-testid="permission-blocker">
          <b>{t('permissions.blockers')}</b>
          <Findings blockers={blockers} />
        </div>
      )}
    </>
  )
}

/**
 * The inspector's section for one node, about the saved file: with unsaved
 * changes it only says to save. Nothing at all on an engine without the route.
 * The answer is asked for once per open document, above the selection (SidePanel).
 */
export function PermissionsSection({ doc, nodeId, permissions }: { doc: DocState; nodeId: string; permissions: Permissions }) {
  const { t } = useI18n()
  const { view, unsupported, retry } = permissions
  const unsaved = doc.isNew || isDirty(doc)
  const shown = unsaved ? { kind: 'unsaved' as const } : doc.conflict ? { kind: 'changed' as const } : view
  if (unsupported || !shown) return null
  return (
    <section className="ins-section" data-testid="section-permissions">
      <h3 className="ins-head">{t('permissions.title')}</h3>
      {shown.kind === 'ready' ? <NodeReportView report={shown} nodeId={nodeId} /> : <Unread view={shown} retry={doc.conflict ? undefined : retry} />}
    </section>
  )
}

/** Predicted refusals of one step in the engine's words: message, suggestion, then the code. */
function Findings({ blockers }: { blockers: Blocker[] }) {
  const { t } = useI18n()
  const plain = (code: string) => {
    const key = plainDiagnostic(code)
    return key && <span className="nr-chk-d">{t(key)}</span>
  }
  return (
    <ul>
      {blockers.map((b, i) => (
        <li key={i}>
          {plain(b.code)}
          <SafeText text={stepMessage(b)} />
          {b.suggestion && (
            <span className="nr-chk-d">
              <SafeText text={b.suggestion} />
            </span>
          )}
          <span className="mono perm-meta perm-code">
            <SafeText text={b.code} />
          </span>
        </li>
      ))}
    </ul>
  )
}

// The list is headed by the step, so the engine's `node "x": ` lead is left out.
function stepMessage(b: Blocker): string {
  const lead = `node "${b.node}": `
  return b.message.startsWith(lead) ? b.message.slice(lead.length) : b.message
}

function Blockers({ view }: { view: PermissionsReady }) {
  const { t } = useI18n()
  if (view.blockers.length === 0) return null
  const steps = [...new Set(view.blockers.map((b) => b.node))]
  return (
    <div className="perm-blockers" role="status" data-testid="permission-blockers">
      <b>{t('permissions.blockers')}</b>
      {steps.map((step) => (
        <div key={step}>
          <span className="mono">
            <SafeText text={step} />
          </span>
          <Findings blockers={view.blockers.filter((b) => b.node === step)} />
        </div>
      ))}
    </div>
  )
}

/** Every step's permissions before a run, on New run and in the editor. A graph that declares nothing gets one calm sentence. */
export function PermissionsPanel({ view, retry }: { view: PermissionsView | null; retry?: () => void }) {
  const { t } = useI18n()
  const word = useWord()
  const title = useId()
  // A graph that does not validate is already explained by the preflight diagnostics.
  if (!view || view.kind === 'invalid') return null
  return (
    <section className="perm-panel" aria-labelledby={title} data-testid="permissions-panel">
      <h2 className="nr-label" id={title}>
        {t('permissions.title')}
      </h2>
      {view.kind !== 'ready' ? <Unread view={view} retry={retry} /> : <PanelReport view={view} word={word} />}
    </section>
  )
}

function PanelReport({ view, word }: { view: PermissionsReady; word: ReturnType<typeof useWord> }) {
  const { t } = useI18n()
  const declaring = declaringSteps(view.report)
  const quiet = declaring === 0 && view.blockers.length === 0
  return (
    <>
      <Blockers view={view} />
      <p className="perm-note" data-testid="permissions-summary">
        {quiet ? t('permissions.quiet') : <>{t('permissions.summary', { count: declaring })} {word(modeWord(view.report.mode))}</>}
      </p>
      {/* Keyed, so that a newly read report opens or closes the details by its own content. */}
      <details className="perm-details" key={String(quiet)} open={!quiet}>
        <summary data-testid="permissions-details">{t('permissions.details')}</summary>
        {/* As long as it needs: the page or the dialog scrolls and the start button stays in view. */}
        {view.report.nodes.map((n) => (
          <div className="perm-step" key={n.id} data-testid={`permissions-step-${n.id}`}>
            <h3>
              <span className="mono">{n.id}</span>
            </h3>
            <StepPermissions node={n} mode={view.report.mode} sources={view.sources[n.id]} />
          </div>
        ))}
      </details>
    </>
  )
}
