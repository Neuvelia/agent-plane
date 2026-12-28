import { renderToStaticMarkup } from 'react-dom/server'
import { AttemptDetail, StepDetail } from '../src/inspector/Detail'
import { steps } from '../src/inspector/model'
import { nodeView, type RunView } from '../src/reducer'
import type { GraphSummary } from '../src/types'

// Renders node detail as the revised run inspector shows it (F2.5g), for the evidence
// tests of F2.6/F2.7/F2.8a/F2.10 that used to render NodePanel.

/** The inspector's detail of one step that is not a loop attempt, as static markup. */
export function stepMarkup(run: RunView, graph: GraphSummary, nodeId: string, onOpenNode?: (id: string) => void): string {
  const step = steps(run, graph).find((s) => s.id === nodeId)
  if (!step) throw new Error(`no step ${nodeId} in the graph summary`)
  return renderToStaticMarkup(
    <>
      <StepDetail run={run} step={step} graph={graph} lost={false} onOpenNode={onOpenNode} />
    </>,
  )
}

/** The inspector's detail of attempt `number` of a loop node, as chosen on the timeline. */
export function attemptMarkup(run: RunView, graph: GraphSummary, nodeId: string, number: number): string {
  const step = steps(run, graph).find((s) => s.id === nodeId)
  const attempt = nodeView(run, nodeId).attempts.find((a) => a.number === number)
  if (!step || !attempt) throw new Error(`no attempt ${number} of ${nodeId}`)
  const kind = graph.nodes.find((n) => n.id === nodeId)?.type
  return renderToStaticMarkup(
    <>
      <AttemptDetail run={run} step={step} attempt={attempt} kind={kind} graph={graph} />
    </>,
  )
}
