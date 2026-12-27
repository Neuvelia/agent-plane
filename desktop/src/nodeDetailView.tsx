import type { ActivityItem } from './activity'
import type { NotObserved } from './compare'
import { useI18n } from './i18n/context'
import { SafeText } from './safeText'
import { formatDateTime, type MessageKey } from './i18n'
import { formatDuration } from './insight'
import { factsModel, filesModel, FINGERPRINT_PREFIX, outsideCount, type FilesModel, type NodeNotObserved } from './nodeDetail'
import type { Attempt, AttemptInputView, NodeView, RunView } from './reducer'
import { HelpTip, KeyValue } from './ui/primitives'

// F2.7 node detail sections. Every value shown is untrusted run data (paths,
// tool names, assistant text, IDs) and is rendered as text only: no HTML, no
// links built from values, nothing that opens a path.

export const NOT_OBSERVED: Record<NotObserved, MessageKey> = {
  shell: 'compare.notObserved.shell',
  failed: 'compare.notObserved.failed',
  running: 'compare.notObserved.running',
  not_recorded: 'compare.notObserved.not_recorded',
}

export const NODE_NOT_OBSERVED: Record<NodeNotObserved, MessageKey> = {
  shell: 'files.nodeNotObserved.shell',
  no_files: 'files.nodeNotObserved.no_files',
  not_started: 'files.nodeNotObserved.not_started',
  failed: 'files.nodeNotObserved.failed',
  running: 'files.nodeNotObserved.running',
  not_recorded: 'files.nodeNotObserved.not_recorded',
}

/** FR1: node-run ID, start, end, duration and adapter. Unknown values read unknown. */
export function NodeFacts({ node }: { node: NodeView }) {
  const { t, locale } = useI18n()
  const f = factsModel(node)
  const unknown = <span className="mu">{t('node.facts.unknown')}</span>
  const time = (iso?: string) => (iso ? <span>{formatDateTime(locale, iso)}</span> : unknown)
  const duration = f.running ? <span className="mu">{t('node.facts.running')}</span> : f.durationMs === undefined ? unknown : <span>{formatDuration(f.durationMs, locale)}</span>
  const rows = [
    { name: t('node.facts.nodeRunId'), value: f.nodeRunId ? <span data-testid="fact-node-run">{f.nodeRunId}</span> : unknown },
    { name: t('node.facts.started'), value: <span data-testid="fact-started">{time(f.startedAt)}</span> },
    { name: t('node.facts.finished'), value: <span data-testid="fact-finished">{f.running ? <span className="mu">{t('node.facts.running')}</span> : time(f.finishedAt)}</span> },
    { name: t('node.facts.duration'), value: <span data-testid="fact-duration">{duration}</span> },
  ]
  if (f.adapter) rows.push({ name: t('node.facts.adapter'), value: <span data-testid="fact-adapter">{`${f.adapter.id} ${f.adapter.version}`.trim()}</span> })
  return (
    <section className="node-facts" aria-label={t('node.facts')} data-testid="node-facts">
      <KeyValue rows={rows} />
    </section>
  )
}

function Observed({ model }: { model: FilesModel }) {
  const { t } = useI18n()
  if (!model.observed) {
    const key = model.nodeNotObserved ? NODE_NOT_OBSERVED[model.nodeNotObserved] : NOT_OBSERVED[model.notObserved ?? 'not_recorded']
    return <div className="mu" data-testid="files-not-observed">{t(key)}</div>
  }
  return (
    <div data-testid="files-observed">
      <div className="lb">
        {t('files.observed')} · <span data-testid="files-count">{t('compare.filesCount', { count: model.observed.length })}</span>
      </div>
      <ul className="mono">
        {model.observed.map((path) => (
          <li key={path} data-testid="observed-file">
            <SafeText text={path} />
          </li>
        ))}
      </ul>
    </div>
  )
}

function DiffSummary({ model }: { model: FilesModel }) {
  const { t } = useI18n()
  if (!model.observed) return null
  const outside = outsideCount(model.scope)
  return (
    <div className="mu" data-testid="diff-summary">
      <span className="lb">{t('files.diffSummary')}: </span>
      <span>{t('compare.filesCount', { count: model.observed.length })}</span>
      {' · '}
      <span data-testid="diff-outside">{model.scope.kind === 'indeterminate' ? t('compare.scopeIndeterminate') : outside === undefined ? t('files.scopeNotChecked') : t('files.outside', { count: outside })}</span>
      {' · '}
      <span data-testid="diff-no-contents">{t('files.noContents')}</span>
    </div>
  )
}

function Reported({ model, dropped }: { model: FilesModel; dropped: number }) {
  const { t } = useI18n()
  if (model.reported.length === 0 && dropped === 0) return null
  return (
    <div data-testid="files-reported">
      <div className="lb">{t('files.reported')}</div>
      {/* Reported files come from the bounded activity: say when earlier items may be missing. */}
      {dropped > 0 && <div className="mu" data-testid="files-reported-dropped">{t('files.reportedDropped', { count: dropped })}</div>}
      <ul className="mono">
        {model.reported.map((f) => (
          <li key={f.sequence} data-testid="reported-file">
            <SafeText text={`${f.path} (${f.action})`} />
          </li>
        ))}
      </ul>
    </div>
  )
}

/** FR5-FR7: Git-observed files with the diff summary, and provider claims kept apart. */
export function ChangedFiles({ run, node, attempt, kind }: { run: RunView; node: NodeView; attempt?: Attempt; kind?: string }) {
  const { t } = useI18n()
  const model = filesModel(run, node, attempt, kind)
  return (
    <section className="stack" aria-label={t('files.title')} data-testid="changed-files">
      <Observed model={model} />
      <DiffSummary model={model} />
      <Reported model={model} dropped={node.activity?.droppedItems ?? 0} />
    </section>
  )
}

/** FR15: what attempt_input says about the attempt's input; never the task itself. */
export function AttemptInputSummary({ input }: { input?: AttemptInputView }) {
  const { t } = useI18n()
  if (!input) return <div className="mu" data-testid="attempt-input-none">{t('input.notRecorded')}</div>
  const present = (v: boolean) => t(v ? 'input.present' : 'input.absent')
  const scope = input.scopeOmitted ? t('input.scopeOmitted') : input.intendedScope.length ? input.intendedScope.join(', ') : t('input.scopeNone')
  const refs = [t('input.contextRefs', { present: present(input.contextRefsPresent) }), t('input.envRefs', { present: present(input.environmentRefsPresent) })]
  if (input.referencesOmitted) refs.push(t('input.refsOmitted'))
  return (
    <section aria-label={t('input.title')} data-testid="attempt-input">
      <KeyValue
        rows={[
          {
            name: t('input.fingerprint'),
            value: (
              <span>
                <span data-testid="attempt-fingerprint">{input.taskFingerprint.slice(0, FINGERPRINT_PREFIX)}</span> <HelpTip>{t('input.fingerprintHelp')}</HelpTip>
              </span>
            ),
          },
          { name: t('input.scope'), value: <span data-testid="attempt-scope"><SafeText text={scope} /></span> },
          { name: t('input.refs'), value: <span data-testid="attempt-refs">{refs.join(', ')}</span> },
        ]}
      />
    </section>
  )
}

function itemText(item: ActivityItem, t: ReturnType<typeof useI18n>['t'], finished: boolean): string {
  const status = (s: string) => (s === 'in_progress' && finished ? t('activity.unfinished') : s)
  switch (item.kind) {
    case 'text':
      return item.text
    case 'tool':
      return `${t('activity.tool', { name: item.name })} · ${status(item.status)}`
    case 'command':
      return `${t('activity.command', { id: item.commandId })} · ${status(item.status)}${item.exitCode !== undefined ? ` · ${t('activity.exit', { code: item.exitCode })}` : ''}`
    case 'file':
      return t('activity.file', { path: item.path, action: item.action })
    case 'status':
      return t('activity.status', { code: item.code })
  }
}

const OLDEST_PROGRESS_SCHEMA = 3

/** FR8-FR9: the observable agent activity, in order, each item with the attempt it belongs to. */
export function ActivityView({ run, node }: { run: RunView; node: NodeView }) {
  const { t } = useI18n()
  const activity = node.activity
  // A tool call left in_progress never finished when the run is over, or when a resume did not continue its node run.
  const ended = run.status !== 'running'
  const lostAt = node.lostAtSequence ?? 0
  const attemptNumber = (id?: string) => node.attempts.find((a) => a.id === id)?.number
  const omitted = run.progressOmitted
  return (
    <section className="stack" aria-label={t('node.activity')} data-testid="activity">
      {omitted && (
        <div className="mu" data-testid="activity-omitted">
          {t('activity.omitted', { retained: omitted.retainedEvents, live: omitted.liveEvents })}
        </div>
      )}
      {activity && activity.droppedItems > 0 && <div className="mu" data-testid="activity-dropped">{t('activity.dropped', { count: activity.droppedItems })}</div>}
      {activity && activity.droppedChars > 0 && <div className="mu">{t('activity.droppedChars', { count: activity.droppedChars })}</div>}
      {!activity || activity.items.length === 0 ? (
        <div className="mu" data-testid="activity-none">
          {t(run.schemaVersion !== undefined && run.schemaVersion < OLDEST_PROGRESS_SCHEMA ? 'activity.oldSchema' : 'activity.notRecorded')}
        </div>
      ) : (
        <ol className="activity-list">
          {activity.items.map((item, index) => {
            const n = attemptNumber(item.attemptId)
            return (
              <li key={`${item.kind}-${item.sequence}`} data-testid="activity-item" data-kind={item.kind}>
                <span className="mu">{n !== undefined ? t('activity.attempt', { n }) : t('activity.node')}</span>
                {item.kind === 'text' ? (
                  <pre className="log small" tabIndex={0} aria-label={t('activity.message', { n: index + 1 })}>
                    <SafeText text={item.text} />
                  </pre>
                ) : <span className="mono"> <SafeText text={itemText(item, t, ended || item.sequence < lostAt)} /></span>}
              </li>
            )
          })}
        </ol>
      )}
    </section>
  )
}
