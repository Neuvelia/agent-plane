import { useMemo, useState } from 'react'
import { criticalPath } from '../criticalPath'
import { GraphMap } from '../GraphMap'
import { useI18n } from '../i18n'
import { filterEvents, timeline, type EventFilter } from '../insight'
import { matchingNodes, type NodeFilter } from '../nodeFilter'
import { clockTime, NodeFilterBar, OutcomeCard, RunIdentity, RunSummaryCard } from '../overview'
import type { RunView } from '../reducer'
import { NodeTimeline } from '../timelineView'
import type { GraphSummary } from '../types'
import { CodeView, EventLog, type EventRow } from '../ui/data'
import { Card, HelpTip, SegmentedControl } from '../ui/primitives'

// "Graph, timeline and events": the run overview of F2.5/F2.6 (figures,
// critical path, what failed, live graph with YAML, node timeline, event log),
// one entry below the revised inspector's timeline (ADR-0072). Behaviour is
// unchanged; only where it lives moved.

export type GraphView = 'map' | 'yaml' | 'split'

function EventsCard({ run }: { run: RunView }) {
  const { t } = useI18n()
  const [filter, setFilter] = useState<EventFilter>('all')
  const rows: EventRow[] = filterEvents(run.tail, filter).map((e) => ({
    sequence: e.sequence,
    time: clockTime(e.timestamp),
    type: e.type,
    node: e.node,
    detail: e.detailKey ? t(e.detailKey) : e.detail,
    tone: e.kind === 'failed' ? 'x' : e.kind === 'human' ? 'w' : e.kind === 'retried' ? 'b' : undefined,
  }))
  return (
    <Card title={t('run.eventsTitle')} subtitle={run.eventCount > run.tail.length ? t('events.showing', { count: run.tail.length, total: run.eventCount }) : undefined} action={<HelpTip>{t('run.eventsHelp')}</HelpTip>} testId="run-events">
      <SegmentedControl label={t('events.filter')} value={filter} onChange={setFilter} segments={(['all', 'failed', 'retried', 'human'] as const).map((f) => ({ value: f, label: t(`events.${f}`), testId: `events-${f}` }))} />
      <EventLog rows={rows} emptyLabel={t('events.empty')} label={t('run.eventsTitle')} />
    </Card>
  )
}

export function RunOverview({ run, graph, yaml, lost, focus, onOpenNode }: { run: RunView; graph: GraphSummary | null; yaml: string; lost: boolean; focus: string | null; onOpenNode: (id: string) => void }) {
  const { t } = useI18n()
  const [view, setView] = useState<GraphView>('map')
  const [nodeFilter, setNodeFilter] = useState<NodeFilter>('all')
  const path = useMemo(() => (graph ? criticalPath(run, graph) : undefined), [run, graph])
  const critical = useMemo<ReadonlySet<string>>(() => new Set(path?.nodes ?? []), [path])
  const dimmed = useMemo<ReadonlySet<string>>(() => {
    if (nodeFilter === 'all') return new Set<string>()
    const keep = new Set(matchingNodes(run, graph, nodeFilter))
    return new Set((graph ? graph.nodes.map((n) => n.id) : run.order).filter((id) => !keep.has(id)))
  }, [run, graph, nodeFilter])
  const tl = timeline(run)
  const caption = tl && tl.bucketSeconds > 1 ? t('run.timelineBucket', { seconds: tl.bucketSeconds }) : undefined
  return (
    <div className="ri-col ri-wide" data-testid="ri-overview-pane">
      <div className="ri-dh">
        <h2>{t('ri.overview')}</h2>
        <span className="mono mu" data-testid="event-count">
          {t('run.events', { count: run.eventCount })}
        </span>
      </div>
      <RunIdentity run={run} />
      <RunSummaryCard run={run} graph={graph} path={path} lost={lost} />
      <OutcomeCard run={run} onOpen={onOpenNode} />
      <Card
        title={t('run.liveGraph')}
        testId="graph-card"
        action={
          <span className="row">
            <SegmentedControl
              label={t('run.view')}
              value={view}
              onChange={setView}
              segments={[
                { value: 'map', label: t('run.view.map'), testId: 'view-map' },
                { value: 'yaml', label: t('run.view.yaml'), testId: 'view-yaml' },
                { value: 'split', label: t('run.view.split'), testId: 'view-split' },
              ]}
            />
            <HelpTip>{t('run.liveGraphHelp')}</HelpTip>
          </span>
        }
      >
        <div className={`graph-body view-${view}`}>
          {view !== 'yaml' && <div className="graph-map">{graph ? <GraphMap graph={graph} run={run} selected={focus} onSelect={onOpenNode} critical={critical} dimmed={dimmed} /> : <div className="empty-state">{t('run.loadingGraph')}</div>}</div>}
          {view !== 'map' && <CodeView text={yaml} testId="graph-yaml" label={t('run.view.yaml')} />}
        </div>
      </Card>
      <Card title={t('run.timeline')} subtitle={caption} action={<HelpTip>{t('run.timelineHelp')}</HelpTip>} testId="run-timeline">
        <NodeFilterBar run={run} graph={graph} filter={nodeFilter} onChange={setNodeFilter} />
        {tl && tl.rows.length > 0 ? <NodeTimeline timeline={tl} selected={focus} critical={critical} hidden={dimmed} onSelect={onOpenNode} /> : <div className="mu empty-line">{t('run.timelineEmpty')}</div>}
      </Card>
      <EventsCard run={run} />
    </div>
  )
}
