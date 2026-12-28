import type { Op } from './types'

// Edits made faster than the engine answers (#535). An operation patches one
// part of the file, so it can wait for the ones before it and be applied to
// their result. The exception is an operation that writes a whole list or map:
// it was put together from the value on screen, so after another change of the
// same value it would silently undo that change.

/** The value an operation writes as a whole, or null for one that patches a single thing. */
function wholeValue(op: Op): string | null {
  switch (op.op) {
    case 'set_config':
    case 'set_loop_config':
      return typeof op.value === 'object' && op.value !== null ? valueKey(op) : null
    case 'set_loop_bindings':
    case 'set_units':
      return valueKey(op)
    default:
      return null
  }
}

/** Names the value an operation changes, equal for every operation that changes the same one. */
function valueKey(op: Op): string {
  switch (op.op) {
    case 'set_config':
    case 'unset_config':
      return JSON.stringify(['config', op.node, op.path])
    case 'set_loop_config':
    case 'unset_loop_config':
      return JSON.stringify(['loop_config', op.node, op.path])
    default:
      return JSON.stringify([op.op, 'node' in op ? op.node : null])
  }
}

export interface OpQueue {
  /** Whether the engine still works on an earlier edit. */
  busy: () => boolean
  /** Whether these operations would undo an edit that is not answered yet. */
  wouldUndo: (ops: Op[]) => boolean
  /** Runs the edit after every earlier one has ended, however those ended; at once when there is none. */
  run: <T>(ops: Op[], edit: () => Promise<T>) => Promise<T>
}

export function createOpQueue(): OpQueue {
  const waiting = new Set<Op[]>()
  let last: Promise<unknown> = Promise.resolve()
  return {
    busy: () => waiting.size > 0,
    wouldUndo: (ops) => {
      const changing = new Set([...waiting].flat().map(valueKey))
      return ops.some((op) => {
        const whole = wholeValue(op)
        return whole !== null && changing.has(whole)
      })
    },
    run: (ops, edit) => {
      const answer = (waiting.size === 0 ? edit() : last.then(edit)).finally(() => waiting.delete(ops))
      waiting.add(ops)
      last = answer.catch(() => undefined)
      return answer
    },
  }
}
