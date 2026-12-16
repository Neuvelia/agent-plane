import { EdgeValueBox, ValueFacts } from './editor/EdgeValueBox'
import { useI18n } from './i18n/context'
import type { MessageKey } from './i18n'
import { COLLAPSE_BYTES, dataModel, sourceRef, type DataSource, type PortValueView } from './nodeData'
import type { GraphPortSummary, GraphSummary } from './types'
import { Button, StateMessage, Tag } from './ui/primitives'
import { useRunValues } from './useRunValues'
import type { ValuesState } from './nodeData'

// F2.7 section D: what a node was given and what it produced, as recorded
// values (opt-in, ADR-0023). Values are untrusted user data rendered only as
// text through the edge inspector's value box (no markup, no link, an
// artifact_ref is its reference string). Nothing is stored or logged here.

type Translate = ReturnType<typeof useI18n>['t']

function stateText(view: Exclude<PortValueView, { state: 'loading' | 'value' }>, t: Translate): string {
  switch (view.state) {
    case 'node_not_finished':
    case 'node_failed_or_skipped':
      return t(`data.${view.state}`, { status: t(`editor.edgeValue.status.${view.status}`) })
    case 'older_run':
      return t('editor.edgeValue.older_run.text', { version: view.schemaVersion })
    case 'ambiguous':
      return t('editor.edgeValue.ambiguous.text', { first: view.sequences[0], second: view.sequences[1] })
    case 'not_bound':
      return t('data.not_bound.text')
    case 'ambiguous_binding':
      return t('data.ambiguous_binding.text', { sources: view.sources.map((x) => (x.kind === 'node' ? `${x.node}.${x.port}` : sourceRef(x))).join(', ') })
    case 'run_unavailable':
      return t('data.run_unavailable.text')
    case 'not_recorded':
      return t('data.not_recorded.text')
    default:
      return t(`editor.edgeValue.${view.state}.text`)
  }
}

const TITLE: Record<Exclude<PortValueView['state'], 'loading'>, MessageKey> = {
  node_not_finished: 'editor.edgeValue.node_not_finished.title',
  node_failed_or_skipped: 'editor.edgeValue.node_failed_or_skipped.title',
  older_run: 'editor.edgeValue.older_run.title',
  not_recorded: 'editor.edgeValue.not_recorded.title',
  no_value_for_port: 'editor.edgeValue.no_value_for_port.title',
  ambiguous: 'editor.edgeValue.ambiguous.title',
  value_not_carried: 'editor.edgeValue.value_not_carried.title',
  value: 'editor.edgeValue.value.title',
  run_unavailable: 'editor.edgeValue.run_unavailable.title',
  not_bound: 'data.not_bound.title',
  ambiguous_binding: 'editor.edgeValue.ambiguous.title',
}

function PortValue({ view, label }: { view: PortValueView; label: string }) {
  const { t } = useI18n()
  if (view.state === 'loading') return <span className="mu" data-testid="data-state" data-state="loading">{t('editor.edgeValue.loading.title')}</span>
  if (view.state === 'value') {
    return (
      <details className="data-value" open={view.value.sizeBytes <= COLLAPSE_BYTES} data-testid="data-state" data-state="value">
        <summary>{t('data.showValue')}</summary>
        <EdgeValueBox key={view.value.sequence} value={view.value} label={label} incomplete={false} />
      </details>
    )
  }
  return (
    <div data-testid="data-state" data-state={view.state}>
      <b>{t(TITLE[view.state])}</b> <span className="mu">{stateText(view, t)}</span>
      {view.state === 'value_not_carried' && <ValueFacts value={view.value} />}
    </div>
  )
}

function PortHead({ port, source }: { port: GraphPortSummary; source?: DataSource }) {
  const { t } = useI18n()
  return (
    <div className="row">
      <b className="mono">{port.name}</b>
      <Tag>{port.type}</Tag>
      <span className="mu">{t(port.required ? 'data.required' : 'data.optional')}</span>
      {source && (
        <span className="mu" data-testid="data-source">
          {t('data.from')} <span className="mono">{source.kind === 'node' ? `${source.node}.${source.port}` : sourceRef(source)}</span>
        </span>
      )}
    </div>
  )
}

/** The Data tab for given values; DataTab below reads them for a run. */
export function DataView({ summary, nodeId, kind, values, onOpenSettings }: { summary?: GraphSummary; nodeId: string; kind?: string; values: ValuesState; onOpenSettings?: () => void }) {
  const { t } = useI18n()
  const model = dataModel(summary, nodeId, values)
  // One link to the switch, not one per port: recording is a property of the whole run.
  const notRecorded = model.kind === 'ports' && [...model.inputs, ...model.outputs].some((row) => row.view.state === 'not_recorded')
  const lost = values.lost === true
  return (
    <section className="stack" aria-label={t('data.tab')} data-testid="node-data">
      {notRecorded && onOpenSettings && (
        <div className="row">
          <Button size="sm" onClick={onOpenSettings} data-testid="data-open-settings">
            {t('data.openSettings')}
          </Button>
        </div>
      )}
      {(kind === 'agent' || kind === 'shell') && <div className="mu" data-testid="data-raw-note">{t(kind === 'agent' ? 'data.rawTask' : 'data.rawCommand')}</div>}
      {/* One marker for the whole tab: a lost stream leaves every state, not only values, possibly stale. */}
      {lost && (
        <div data-testid="data-incomplete">
          <Tag>{t('editor.edgeValue.incomplete')}</Tag>
        </div>
      )}
      {model.kind === 'summary_loading' ? (
        <StateMessage kind="loading" testId="data-summary-loading">
          {t('data.summaryLoading')}
        </StateMessage>
      ) : model.kind === 'bindings_unavailable' ? (
        <StateMessage kind="empty" testId="data-bindings-unavailable">
          {t('data.bindingsUnavailable')}
        </StateMessage>
      ) : (
        <>
          <div className="lb">{t('data.inputs')}</div>
          {model.inputs.length === 0 && <div className="mu">{t('data.noInputs')}</div>}
          {model.inputs.map((row) => (
            <div key={row.port.name} className="data-port" data-testid="data-input" data-port={row.port.name}>
              <PortHead port={row.port} source={row.source} />
              <PortValue view={row.view} label={t('data.valueOf', { name: row.port.name })} />
            </div>
          ))}
          <div className="lb">{t('data.outputs')}</div>
          {model.outputs.length === 0 && <div className="mu">{t('data.noOutputs')}</div>}
          {model.outputs.map((row) => (
            <div key={row.port.name} className="data-port" data-testid="data-output" data-port={row.port.name}>
              <PortHead port={row.port} />
              <PortValue view={row.view} label={t('data.valueOf', { name: row.port.name })} />
            </div>
          ))}
        </>
      )}
    </section>
  )
}

/** The Data tab of a run: values are read only while the tab is open, and dropped when it closes. */
export function DataTab({ runId, summary, nodeId, kind, onOpenSettings }: { runId?: string; summary?: GraphSummary; nodeId: string; kind?: string; onOpenSettings?: () => void }) {
  const stream = useRunValues(runId)
  return <DataView summary={summary} nodeId={nodeId} kind={kind} values={{ load: stream.load, values: stream.values, lost: stream.lost }} onOpenSettings={onOpenSettings} />
}
