import { useId } from 'react'
import { useI18n } from './i18n'
import { declaringSteps, type Blocker, type NodePermissions, type PermissionsReady } from './permissionsModel'
import { heldWord, modeWord, permissionName, requestWords, sourceWord, stateWord, type Word } from './permissionsText'
import { SafeText } from './safeText'
import { usePermissions, type PermissionsView } from './usePermissions'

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

/** One step's permissions, secret names and warnings. */
function StepPermissions({ node, mode, sources }: { node: NodePermissions; mode: string; sources?: Record<string, string> }) {
  const { t } = useI18n()
  const word = useWord()
  if (node.permissions.length === 0) return <p className="perm-note">{t('permissions.none')}</p>
  return (
    <>
      <dl className="perm-list">
        {node.permissions.map((p) => {
          const request = requestWords(p)
          const held = heldWord(p, mode)
          const source = sources?.[p.name]
          return (
            <div className="perm-row" key={p.name} data-testid={`permission-${p.name}`}>
              <dt>{word(permissionName(p.name))}</dt>
              <dd>
                <span>
                  {word(request.word)} <Values values={request.values} />
                </span>
                <span className="perm-meta">
                  {/* An undeclared permission comes from nowhere: its request line already says so. */}
                  {source !== undefined && source !== 'not_declared' && <>{t('permissions.sourceLabel')} {word(sourceWord(source))} · </>}
                  {t('permissions.stateLabel')} {word(stateWord(p.state))}
                  {held && <> · {word(held)}</>}
                </span>
              </dd>
            </div>
          )
        })}
      </dl>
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

/** A line for the states that have no report. */
function Unread({ view }: { view: Exclude<PermissionsView, PermissionsReady> }) {
  const { t } = useI18n()
  return (
    <p className="mu perm-note" role="status" data-testid="permissions-unread">
      {t(`permissions.${view.kind}`)}
    </p>
  )
}

/** The inspector's section for one node; nothing at all when the engine has no permissions route. */
export function PermissionsSection({ text, nodeId }: { text: string; nodeId: string }) {
  const { t } = useI18n()
  const word = useWord()
  const view = usePermissions(text)
  if (!view) return null
  const node = view.kind === 'ready' ? view.report.nodes.find((n) => n.id === nodeId) : undefined
  return (
    <section className="ins-section" data-testid="section-permissions">
      <h3 className="ins-head">{t('permissions.title')}</h3>
      {view.kind !== 'ready' ? (
        <Unread view={view} />
      ) : (
        node && (
          <>
            {node.permissions.length > 0 && <p className="mu perm-note">{word(modeWord(view.report.mode))} {t('permissions.editInYaml')}</p>}
            <StepPermissions node={node} mode={view.report.mode} sources={view.sources[nodeId] ?? {}} />
            {view.blockers.filter((b) => b.node === nodeId).map((b, i) => (
              <p className="perm-note perm-warn" key={i} data-testid="permission-blocker">
                <Finding blocker={b} />
              </p>
            ))}
          </>
        )
      )}
    </section>
  )
}

/** A predicted refusal in the engine's words, with what it suggests. */
function Finding({ blocker }: { blocker: Blocker }) {
  return (
    <>
      <span className="mono">
        <SafeText text={blocker.code} />
      </span>{' '}
      <SafeText text={blocker.message} />
      {blocker.suggestion && (
        <span className="nr-chk-d">
          <SafeText text={blocker.suggestion} />
        </span>
      )}
    </>
  )
}

function Blockers({ view }: { view: PermissionsReady }) {
  const { t } = useI18n()
  if (view.blockers.length === 0) return null
  return (
    <div className="perm-blockers" role="alert" data-testid="permission-blockers">
      <b>{t('permissions.blockers')}</b>
      <ul>
        {view.blockers.map((b, i) => (
          <li key={i}>
            <Finding blocker={b} />
          </li>
        ))}
      </ul>
    </div>
  )
}

/** Every step's permissions before a run. A graph that declares nothing gets one calm sentence. */
export function PermissionsPanel({ view }: { view: PermissionsView | null }) {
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
      {view.kind !== 'ready' ? <Unread view={view} /> : <PanelReport view={view} word={word} />}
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
        {/* Bounded, so a large graph does not push Run off the screen; focusable to scroll by keyboard. */}
        <div className="perm-steps" role="group" aria-label={t('permissions.title')} tabIndex={0}>
          {view.report.nodes.map((n) => (
            <div className="perm-step" key={n.id} data-testid={`permissions-step-${n.id}`}>
              <h3>
                <span className="mono">{n.id}</span>
              </h3>
              <StepPermissions node={n} mode={view.report.mode} sources={view.sources[n.id]} />
            </div>
          ))}
        </div>
      </details>
    </>
  )
}
