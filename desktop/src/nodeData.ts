import { sourceValueView, type SourceValueView } from './editor/edgeValue'
import type { GraphBindingSummary, GraphPortSummary, GraphSummary } from './types'
import type { RunValues } from './values'
import type { ValuesLoad } from './useRunValues'

// F2.7 section D: the Data tab of node detail. The resolved input of a node is
// the recorded value of the source each binding names (a binding does not
// transform a value, decision 1), so this model only joins the graph summary's
// declared ports and bindings with the shared values reducer (F2.3 requirement
// 15). It decides nothing about the graph and never guesses: every port gets
// exactly one state.

export type DataSource = { kind: 'node'; node: string; port: string } | { kind: 'input'; name: string }

/** The states of one port: the shared value states plus the ones that exist only here (FR13). */
export type PortValueView =
  | SourceValueView
  | { state: 'loading' }
  | { state: 'run_unavailable' }
  /** The input is declared but no binding feeds it (an optional input left unbound). */
  | { state: 'not_bound' }
  /** More than one binding targets the input (only in a graph that would not validate): shown, never guessed. */
  | { state: 'ambiguous_binding'; sources: DataSource[] }

export interface InputRow {
  port: GraphPortSummary
  source?: DataSource
  view: PortValueView
}

export interface OutputRow {
  port: GraphPortSummary
  view: PortValueView
}

export type DataModel =
  /** The run's graph summary has not arrived yet. */
  | { kind: 'summary_loading' }
  /** The engine sent no ports or bindings (older engine). */
  | { kind: 'bindings_unavailable' }
  | { kind: 'ports'; inputs: InputRow[]; outputs: OutputRow[] }

export interface ValuesState {
  load: ValuesLoad
  values?: RunValues
  /** The values stream ended other than normally: what was received may be incomplete. */
  lost?: boolean
}

function sourceOf(binding: GraphBindingSummary): DataSource | undefined {
  const { node, port, input } = binding.source
  if (node && port) return { kind: 'node', node, port }
  if (input) return { kind: 'input', name: input }
  return undefined
}

/** The source reference in the values reducer's form: `NODE.outputs.PORT` or `inputs.NAME`. */
export const sourceRef = (source: DataSource): string => (source.kind === 'node' ? `${source.node}.outputs.${source.port}` : `inputs.${source.name}`)

// The same run-level precedence as the edge inspector's runView: a run the
// engine cannot read, or a stream that ended without a single event, is
// "run unavailable", never a verdict about the values.
function viewOf(values: ValuesState, ref: string): PortValueView {
  if (values.load === 'unavailable') return { state: 'run_unavailable' }
  if (!values.values || values.values.lastSequence === 0) return { state: values.load === 'ready' ? 'run_unavailable' : 'loading' }
  return sourceValueView(values.values, ref)
}

function inputRow(port: GraphPortSummary, bindings: GraphBindingSummary[], values: ValuesState): InputRow {
  const sources = bindings.filter((b) => b.target.input === port.name).flatMap((b) => sourceOf(b) ?? [])
  if (sources.length === 0) return { port, view: { state: 'not_bound' } }
  if (sources.length > 1) return { port, view: { state: 'ambiguous_binding', sources } }
  return { port, source: sources[0], view: viewOf(values, sourceRef(sources[0]!)) }
}

/** dataModel is the Data tab of node `nodeId` for one run; `summary` is undefined until it arrives. */
export function dataModel(summary: GraphSummary | undefined, nodeId: string, values: ValuesState): DataModel {
  if (!summary) return { kind: 'summary_loading' }
  const node = summary.nodes.find((n) => n.id === nodeId)
  if (!summary.bindings || !node?.inputs || !node.outputs) return { kind: 'bindings_unavailable' }
  const bindings = summary.bindings.filter((b) => b.target.node === nodeId)
  const inputs = node.inputs.map((port) => inputRow(port, bindings, values))
  const outputs = node.outputs.map((port): OutputRow => ({ port, view: viewOf(values, `${nodeId}.outputs.${port.name}`) }))
  return { kind: 'ports', inputs, outputs }
}

/** Values over this many bytes start collapsed (FR12). */
export const COLLAPSE_BYTES = 2 * 1024
