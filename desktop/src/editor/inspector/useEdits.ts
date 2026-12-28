import { useCallback, useEffect, useState } from 'react'
import type { Definition, Op } from '../types'
import type { GraphDocument } from '../useGraphDocument'
import { describeChange, type Change } from './model'
import { KEPT } from './TextCommit'

// How the inspector changes the file (F2.2 requirement 8): every committed
// change is one operation batch through the document's applyOps, so the YAML
// view, the canvas and undo follow it. A refusal is shown where the change was
// made, keyed by a `where` string, never as a silent revert.

export type Applied = boolean | typeof KEPT

export interface Pending {
  ops: Op[]
  changes: Change[]
  where: string
  /** Settles the intend() call that asked: the apply result, or false when cancelled. */
  settle: (ok: Applied) => void
}

export interface Edits {
  /** Sends the batch; true when the engine applied it, KEPT when no verdict on it came (it was dropped unread, or could not be asked). */
  apply: (ops: Op[], where: string) => Promise<Applied>
  /** Previews the batch first; applies it at once when it touches nothing but the edited port, else asks. True once applied; false when refused or cancelled, KEPT when no verdict came. */
  intend: (ops: Op[], where: string) => Promise<Applied>
  refusal: (where: string) => string | undefined
  pending: Pending | null
  confirm: () => Promise<void>
  cancel: () => void
  busy: boolean
}

export function useEdits(g: GraphDocument, def: Definition | undefined, nodeId: string | null): Edits {
  const [refusals, setRefusals] = useState<Record<string, string>>({})
  const [pending, setPending] = useState<Pending | null>(null)
  const [working, setWorking] = useState(0)
  // A different node starts clean.
  useEffect(() => {
    setRefusals({})
    setPending((p) => {
      p?.settle(false)
      return null
    })
  }, [nodeId])

  const note = (where: string, message?: string) =>
    setRefusals((r) => {
      const next = { ...r }
      if (message) next[where] = message
      else delete next[where]
      return next
    })

  const apply = useCallback(
    async (ops: Op[], where: string): Promise<Applied> => {
      setWorking((n) => n + 1)
      const r = await g.applyOps(ops, { quiet: true })
      setWorking((n) => n - 1)
      note(where, r.ok ? undefined : r.message)
      if (r.ok) return true
      return r.kept ? KEPT : false
    },
    [g],
  )

  const intend = useCallback(
    async (ops: Op[], where: string): Promise<Applied> => {
      if (!def) return false
      setWorking((n) => n + 1)
      const r = await g.previewOps(ops, { typed: true })
      setWorking((n) => n - 1)
      if (!r.ok) {
        note(where, r.message)
        return r.refused ? false : KEPT
      }
      const after = r.doc.definition
      const changes = after ? describeChange(def, after) : []
      if (changes.some((c) => c.what !== 'port')) {
        note(where)
        return new Promise<Applied>((settle) =>
          setPending((old) => {
            old?.settle(false)
            return { ops, changes, where, settle }
          }),
        )
      }
      return apply(ops, where)
    },
    [apply, def, g],
  )

  const confirm = useCallback(async () => {
    const p = pending
    setPending(null)
    if (p) p.settle(await apply(p.ops, p.where))
  }, [apply, pending])

  const cancel = () => {
    pending?.settle(false)
    setPending(null)
  }

  return { apply, intend, refusal: (where) => refusals[where], pending, confirm, cancel, busy: working > 0 }
}
