import { useCallback, useEffect, useRef, useState } from 'react'
import { graphPermissions } from './api'
import { isDirty, type DocState } from './editor/doc'
import { useEngineChanges } from './engine'
import type { PermissionsOutcome } from './permissionsModel'

// F3.9c: the permissions of a saved graph. The engine answers for the file
// behind a grant, never for unsaved text (ADR-0039, ADR-0073 decision 3), so it
// is asked again only when the saved version changes, the engine runs again or
// the person retries. An answer is shown only for the version it was asked for.

/** A saved graph: its grant and the hash of the file as the screen last read or wrote it. */
export interface SavedGraph {
  grant: string
  hash: string
}

/** `changed`: the engine answered for another version of the file than the one on screen. */
export type PermissionsView = Exclude<PermissionsOutcome, { kind: 'unsupported' }> | { kind: 'changed' } | { kind: 'checking' }

export interface Permissions {
  /** Null while there is nothing to show: no saved graph, no answer yet, or an engine without the route. */
  view: PermissionsView | null
  /** An answer is awaited. */
  pending: boolean
  /** The engine has no permissions route. */
  unsupported: boolean
  retry: () => void
}

/** A headline to say in place of "ready", with what it is about; without `note` the answer is still awaited. */
export interface PermissionsHead {
  head: { key: 'newrun.head.checking' | 'newrun.head.changed' | 'newrun.head.predicted'; params?: { count: number } }
  note?: 'changed' | 'predicted'
}

/** What a screen that starts runs says instead of "ready", or null when the answer leaves it ready. */
export function permissionsHead({ view, pending }: Pick<Permissions, 'view' | 'pending'>): PermissionsHead | null {
  if (pending) return { head: { key: 'newrun.head.checking' } }
  if (view?.kind === 'changed') return { head: { key: 'newrun.head.changed' }, note: 'changed' }
  const count = view?.kind === 'ready' ? view.blockers.length : 0
  return count === 0 ? null : { head: { key: 'newrun.head.predicted', params: { count } }, note: 'predicted' }
}

function viewOf(outcome: PermissionsOutcome, hash: string): PermissionsView | null {
  if (outcome.kind === 'unsupported') return null
  return outcome.kind === 'ready' && outcome.hash !== hash ? { kind: 'changed' } : outcome
}

/** The open document as a saved graph; null when nothing shows its permissions or it is not the saved file. */
export function savedGraph(doc: DocState, shown: boolean): SavedGraph | null {
  if (!shown || doc.isNew || doc.savedHash === null || doc.conflict || isDirty(doc)) return null
  return { grant: doc.grant, hash: doc.savedHash }
}

/**
 * Asks while `saved` is given and keeps the answer when it is not, so coming back to the same
 * version asks nothing. `reread` has the screen read the file again: a retry of `changed` needs it.
 */
export function usePermissions(saved: SavedGraph | null, reread: () => void): Permissions {
  const [answer, setAnswer] = useState<{ key: string; outcome: PermissionsOutcome } | null>(null)
  // Raised to ask again: the engine runs again, or the person retries.
  const [round, setRound] = useState(0)
  const askAgain = useCallback(() => setRound((n) => n + 1), [])
  useEngineChanges((state) => {
    if (state === 'running') askAgain()
  })
  // Only the newest request may answer. A round whose engine has no route is not asked again.
  const newest = useRef<{ key: string } | null>(null)
  const absentIn = useRef<number | null>(null)
  const grant = saved?.grant
  const key = saved ? JSON.stringify([saved.grant, saved.hash, round]) : null
  useEffect(() => {
    if (grant === undefined || key === null || newest.current?.key === key || absentIn.current === round) return
    const request = { key }
    newest.current = request
    void graphPermissions(grant).then((outcome) => {
      if (newest.current !== request) return
      if (outcome.kind === 'unsupported') absentIn.current = round
      setAnswer({ key, outcome })
    })
  }, [grant, key, round])
  const unsupported = answer?.outcome.kind === 'unsupported'
  if (!saved || unsupported) return { view: null, pending: false, unsupported, retry: askAgain }
  if (answer?.key !== key) return { view: answer ? { kind: 'checking' } : null, pending: true, unsupported, retry: askAgain }
  const view = viewOf(answer!.outcome, saved.hash)
  const retry = () => {
    if (view?.kind === 'changed') reread()
    askAgain()
  }
  return { view, pending: false, unsupported, retry }
}
