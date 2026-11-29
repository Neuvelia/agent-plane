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
  /** The engine sent no ports or bindings (older engine), or the graph summary is not loaded. */
  | { kind: 'bindings_unavailable' }
  | { kind: 'ports'; inputs: InputRow[]; outputs: OutputRow[] }

export interface ValuesState {
  load: ValuesLoad
  values?: RunValues
}

function sourceOf(binding: GraphBindingSummary): DataSource | undefined {
  const { node, port, input } = binding.source
  if (node && port) return { kind: 'node', node, port }
  if (input) return { kind: 'input', name: input }
  return undefined
}

/** The source reference in the values reducer's form: `NODE.outputs.PORT` or `inputs.NAME`. */
export const sourceRef = (source: DataSource): string => (source.kind === 'node' ? `${source.node}.outputs.${source.port}` : `inputs.${source.name}`)

function viewOf(values: ValuesState, ref: string): PortValueView {
  if (values.load === 'unavailable') return { state: 'run_unavailable' }
  if (!values.values || (values.load !== 'ready' && values.values.lastSequence === 0)) return { state: 'loading' }
  return sourceValueView(values.values, ref)
}

/** dataModel is the Data tab of node `nodeId` for one run. */
export function dataModel(summary: GraphSummary | undefined, nodeId: string, values: ValuesState): DataModel {
  const node = summary?.nodes.find((n) => n.id === nodeId)
  if (!summary?.bindings || !node?.inputs || !node.outputs) return { kind: 'bindings_unavailable' }
  const bindings = summary.bindings.filter((b) => b.target.node === nodeId)
  const inputs = node.inputs.map((port): InputRow => {
    const binding = bindings.find((b) => b.target.input === port.name)
    const source = binding ? sourceOf(binding) : undefined
    return source ? { port, source, view: viewOf(values, sourceRef(source)) } : { port, view: { state: 'not_bound' } }
  })
  const outputs = node.outputs.map((port): OutputRow => ({ port, view: viewOf(values, `${nodeId}.outputs.${port.name}`) }))
  return { kind: 'ports', inputs, outputs }
}

/** Values over this many bytes start collapsed (FR12). */
export const COLLAPSE_BYTES = 2 * 1024
