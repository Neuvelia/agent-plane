import type { Diagnostic } from '../types'
import { activeFields } from './inspector/model'
import { NODE_W, makeRef, readLayout, suggestId, type Point, type Rect } from './layout'
import type { Definition, FieldDescriptor, NodeTypeDescriptor, Op, OpenResponse } from './types'
import type { PreviewResult } from './useGraphDocument'

// "Add a step after" (F2.1b requirement 6): the plus at the end of a step adds a
// step, its input port and the edge in one batch. Which kinds can take the output
// is the engine's answer to a preview of that batch, read with the field
// descriptors. Nothing here branches on a node type.

/** The output the new step reads. `create` when the step declares none and the batch adds it. */
export interface Source {
  node: string
  port: string
  type: string
  create: boolean
}

/** The named output, or for a step without outputs the first one its kind always produces; null when there is none. */
export function sourceOf(def: Definition, types: Record<string, NodeTypeDescriptor> | undefined, node: string, port?: string): Source | null {
  const n = def.nodes[node]
  if (!n) return null
  if (port !== undefined) {
    const p = n.outputs?.[port]
    return p ? { node, port, type: p.type, create: false } : null
  }
  if (Object.keys(n.outputs ?? {}).length > 0) return null
  const desc = types?.[n.type]
  if (!desc || desc.outputs_locked) return null
  const first = desc.outputs.find((o) => !o.requires?.length)
  return first ? { node, port: first.name, type: first.type, create: true } : null
}

export interface Plan {
  source: Source
  kind: string
  id: string
  /** The input port the new step gets. */
  input: string
  /** The new step's optional setting that lists inputs to show (a person approving must see what they approve). */
  show?: string
}

export const planFor = (def: Definition, source: Source, kind: string): Plan => ({ source, kind, id: suggestId(kind, Object.keys(def.nodes)), input: source.port })

/** The whole gesture as one batch, so one Undo removes it and a refusal changes nothing. */
export function addAfterOps({ source, kind, id, input, show }: Plan, layout: Record<string, Point>): Op[] {
  const create: Op[] = source.create ? [{ op: 'add_port', node: source.node, direction: 'output', port: source.port, type: source.type, required: true }] : []
  const list: Op[] = show ? [{ op: 'set_config', node: id, path: [show], value: [input] }] : []
  return [
    { op: 'add_node', id, type: kind },
    ...create,
    { op: 'add_port', node: id, direction: 'input', port: input, type: source.type, required: true },
    { op: 'add_edge', from: makeRef(source.node, 'outputs', source.port), to: makeRef(id, 'inputs', input) },
    ...list,
    { op: 'set_layout', nodes: layout },
  ]
}

export type Preview = (ops: Op[]) => Promise<PreviewResult>

/** The engine gave no verdict on a preview, so nothing is known about what can follow. */
export class PreviewFailed extends Error {}

/** The previewed document, or null when the engine refuses the batch; throws PreviewFailed when it gave no verdict. */
async function verdict(preview: Preview, ops: Op[]): Promise<OpenResponse | null> {
  const r = await preview(ops)
  if (r.ok) return r.doc
  if (!r.refused) throw new PreviewFailed(r.message)
  return null
}

/** Input names the starter's settings already stand for (an Agent's `task`). */
function takenInputs(fields: FieldDescriptor[], config: Record<string, unknown>): string[] {
  return fields.filter((f) => f.key && f.key in config).flatMap((f) => (f.excludes ?? []).flatMap((r) => (r.input ? [r.input] : [])))
}

/** A starter that must name an input accepts the output only when some such setting takes its type. */
function takesType(fields: FieldDescriptor[], type: string): boolean {
  const named = fields.filter((f) => f.kind === 'input_name' && f.required)
  return named.length === 0 || named.some((f) => !f.input_types?.length || f.input_types.includes(type))
}

const errorKey = (d: Diagnostic) => `${d.code} ${d.location?.path ?? d.location?.node_id ?? ''}`

const newErrors = (before: Diagnostic[], after: Diagnostic[]): Diagnostic[] => {
  const known = new Set(before.map(errorKey))
  return after.filter((d) => d.severity === 'error' && !known.has(errorKey(d)))
}

/** True when the graph would get an error about something other than the new step, which is still to be filled in. */
function breaks(before: Diagnostic[], after: Diagnostic[], id: string): boolean {
  return newErrors(before, after).some((d) => d.location?.node_id !== id && !d.location?.path?.startsWith(`nodes.${id}`))
}

/** The optional setting that lists the inputs a step shows and takes this type, from the descriptors. */
function showsInputs(fields: FieldDescriptor[], type: string): string | undefined {
  const list = fields.find((f) => !f.required && f.kind === 'list' && f.item?.kind === 'input_name' && (!f.item.input_types?.length || f.item.input_types.includes(type)))
  return list?.key
}

/** The plan that also lists the new input to be shown, when the engine accepts that without any further error. */
async function withShown(plan: Plan, fields: FieldDescriptor[], preview: Preview, without: Diagnostic[]): Promise<Plan> {
  const show = showsInputs(fields, plan.source.type)
  if (!show) return plan
  const shown = { ...plan, show }
  const doc = await verdict(preview, addAfterOps(shown, { [plan.id]: { x: 0, y: 0 } }))
  return doc && newErrors(without, doc.diagnostics).length === 0 ? shown : plan
}

/**
 * The plan for one kind, or null when the engine refuses it, when it would add an
 * error elsewhere in the graph, or when the new step cannot use the output.
 * Rejects with PreviewFailed when the engine could not be asked.
 */
export async function offer(def: Definition, source: Source, kind: string, preview: Preview, before: Diagnostic[] = []): Promise<Plan | null> {
  let plan = planFor(def, source, kind)
  for (;;) {
    const doc = await verdict(preview, addAfterOps(plan, { [plan.id]: { x: 0, y: 0 } }))
    if (!doc || breaks(before, doc.diagnostics, plan.id)) return null
    const config = doc.definition?.nodes[plan.id]?.config ?? {}
    const fields = activeFields(doc.node_types?.[kind]?.config ?? [], config)
    if (!takenInputs(fields, config).includes(plan.input)) return takesType(fields, source.type) ? withShown(plan, fields, preview, doc.diagnostics) : null
    if (plan.input !== source.port) return null
    plan = { ...plan, input: `input_${source.port}` }
  }
}

const GAP_X = 96
const GAP_Y = 24

/** To the right of the source card, moved down until it covers no card. */
export function spotAfter(source: Rect, taken: Rect[], size: { w: number; h: number }): Point {
  const x = Math.round(source.x + source.w + GAP_X)
  let y = Math.round(source.y)
  const hit = () => taken.find((r) => x < r.x + r.w + GAP_Y && r.x < x + size.w + GAP_Y && y < r.y + r.h + GAP_Y && r.y < y + size.h + GAP_Y)
  for (let r = hit(); r; r = hit()) y = Math.round(r.y + r.h + GAP_Y)
  return { x, y }
}

/** The size assumed for a card that is not drawn yet. */
export const NEW_CARD = { w: NODE_W, h: 200 }

/**
 * The positions the batch writes: the new card, and every card that has none
 * stored yet, so the automatic layout does not move them when the graph changes.
 */
export function layoutFor(def: Definition, shown: Record<string, Point>, id: string, spot: Point): Record<string, Point> {
  const stored = readLayout(def)
  const pinned = Object.entries(shown).filter(([node]) => node in def.nodes && !stored[node])
  return { ...Object.fromEntries(pinned.map(([node, p]) => [node, { x: Math.round(p.x), y: Math.round(p.y) }])), [id]: spot }
}
