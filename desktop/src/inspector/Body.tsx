import { useMemo, useState } from 'react'
import { useI18n } from '../i18n/context'
import { nodeView, type RunView } from '../reducer'
import type { GraphSummary } from '../types'
import { AttemptDetail, LiveAttempt, StepDetail } from './Detail'
import { resolveSelection, retryNote, steps, type Selection } from './model'
import { RunOverview } from './Overview'
import { Timeline } from './Timeline'

export interface InspectorBodyProps {
  run: RunView
  graph: GraphSummary | null
  yaml: string
  /** The stream is lost: approvals are disabled and the run is not treated as live. */
  lost: boolean
  /** Opens Settings at Recording, from the Data tab of a run without recorded values (F2.7). */
  onOpenSettings?: () => void
}

/**
 * "What happened" beside the selected moment (F2.5g FR3-FR8): the timeline picks a step or an
 * attempt, the detail column shows it. A pure view of the reduced run; selection is view state.
 */
export function InspectorBody({ run, graph, yaml, lost, onOpenSettings }: InspectorBodyProps) {
  const { t } = useI18n()
  const [chosen, setChosen] = useState<Selection | null>(null)
  const list = useMemo(() => steps(run, graph), [run, graph])
  const sel = resolveSelection(chosen, list)
  const active = run.status === 'running' && !lost
  const kindOf = (id: string) => graph?.nodes.find((n) => n.id === id)?.type
  const openNode = (id: string) => setChosen({ kind: 'node', node: id })
  const step = sel && sel.kind !== 'overview' ? list.find((s) => s.id === sel.node) : undefined
  const attempt = sel?.kind === 'attempt' && step ? nodeView(run, step.id).attempts.find((a) => a.id === sel.attempt) : undefined
  return (
    <div className="ri-body">
      <Timeline list={list} selection={sel} onSelect={setChosen} note={retryNote(list, graph)} runActive={active} />
      <section className="ri-det" aria-label={t('ri.detail')}>
        <div className="ri-swap" key={sel ? (sel.kind === 'overview' ? 'overview' : sel.kind === 'attempt' ? sel.attempt : sel.node) : 'none'}>
          {!sel && <p className="ri-p">{t('ri.noSteps')}</p>}
          {sel?.kind === 'overview' && <RunOverview run={run} graph={graph} yaml={yaml} lost={lost} focus={null} onOpenNode={openNode} />}
          {step && attempt && (attempt.outcome === undefined && !attempt.nodeRunLost && run.status === 'running' ? <LiveAttempt run={run} step={step} attempt={attempt} kind={kindOf(step.id)} /> : <AttemptDetail run={run} step={step} attempt={attempt} kind={kindOf(step.id)} graph={graph} onOpenSettings={onOpenSettings} />)}
          {step && !attempt && <StepDetail run={run} step={step} graph={graph} lost={lost} onOpenNode={openNode} onOpenSettings={onOpenSettings} />}
        </div>
      </section>
    </div>
  )
}
