import type { Op } from './types'

// Two changes made in quick succession (#535): the second waits for the first
// and is sent on the text the first one left, so neither is lost. A change that
// was put together from what the first one replaced must not be sent: it would
// undo the first without a word.

/** An edit the engine applied: its operations and the text they left. */
export interface Landed {
  ops: Op[]
  text: string
}

/** Operations after which a list of loop bindings read earlier may name ends that are gone, or miss some. */
const CHANGES_BINDINGS: ReadonlySet<Op['op']> = new Set(['set_loop_bindings', 'set_loop', 'clear_loop', 'remove_loop_gate_input', 'update_port', 'remove_port', 'rename_node'])

type ConfigOp = Extract<Op, { path: string[] }>
const isConfigOp = (op: Op): op is ConfigOp => 'path' in op
const inLoop = (op: ConfigOp) => op.op === 'set_loop_config' || op.op === 'unset_loop_config'
const overlap = (a: string[], b: string[]) => a.slice(0, b.length).every((part, i) => part === b[i])

function configOutdated(op: ConfigOp, earlier: Op): boolean {
  if (!isConfigOp(earlier) || earlier.node !== op.node || inLoop(earlier) !== inLoop(op)) return false
  // The engine drops the old kind's keys with the kind: a value for one of them would bring it back.
  if (earlier.path[0] === 'kind') return op.path[0] !== 'kind'
  // A list or map is sent whole, with the entries that were on screen. A single value is just the newer choice.
  const whole = 'value' in op && typeof op.value === 'object' && op.value !== null
  return whole && overlap(op.path, earlier.path)
}

function opOutdated(op: Op, earlier: Op): boolean {
  if (op.op === 'set_loop_bindings') return CHANGES_BINDINGS.has(earlier.op)
  if (op.op === 'set_units') return earlier.op === 'set_units' || earlier.op === 'rename_node' || earlier.op === 'remove_node'
  return isConfigOp(op) && configOutdated(op, earlier)
}

/** Whether `ops` were put together from something the edits that landed since have replaced. */
export function outdated(ops: Op[], since: Landed[]): boolean {
  return since.some((edit) => edit.ops.some((earlier) => ops.some((op) => opOutdated(op, earlier))))
}
