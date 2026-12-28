import type { Op } from './types'

// Edits made faster than the engine answers (#535). An edit is sent with the
// text on screen, so an earlier one that lands meanwhile makes it worthless.
// Setting one field to one value means the same after another field changed:
// such an edit waits for its turn. Every other edit was put together from what
// the screen showed (a whole list, a removal and its warning), so it does not
// wait, and is dropped with a reason when the text has changed.

/** Sets or clears one field, whatever the rest of the file says. */
function setsOneValue(op: Op): boolean {
  switch (op.op) {
    case 'set_config':
    case 'set_loop_config':
      return typeof op.value !== 'object' || op.value === null
    case 'unset_config':
    case 'unset_loop_config':
    case 'set_loop_attempts':
      return true
    default:
      return false
  }
}

/** May take away what a later edit is about: its node, port or loop, or a Gate's field when the kind changes. */
function movesTargets(op: Op): boolean {
  if (op.op === 'set_config' || op.op === 'set_loop_config') return op.path[0] === 'kind'
  return ['rename_node', 'remove_node', 'update_port', 'remove_port', 'set_loop', 'clear_loop', 'remove_loop_gate_input'].includes(op.op)
}

export interface OpQueue {
  /**
   * Runs the edit: after every unanswered one if it can wait for them, else at once. It is told to give
   * up when an edit made while it waited may have taken away what it is about.
   */
  run: <T>(ops: Op[], edit: (giveUp: boolean) => Promise<T>) => Promise<T>
}

/** The unanswered edits of one open graph. */
export function createOpQueue(): OpQueue {
  const unanswered = new Set<Op[]>()
  let earlier: Promise<unknown> = Promise.resolve()
  let moves = 0
  return {
    run: (ops, edit) => {
      const waits = unanswered.size > 0 && ops.every(setsOneValue) && ![...unanswered].flat().some(movesTargets)
      if (ops.some(movesTargets)) moves++
      const made = moves
      const answer = (waits ? earlier.then(() => edit(moves !== made)) : edit(false)).finally(() => unanswered.delete(ops))
      unanswered.add(ops)
      earlier = Promise.allSettled([earlier, answer])
      return answer
    },
  }
}
