import { useCallback, useEffect, useState } from 'react'
import { graphPermissions } from './api'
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

function viewOf(outcome: PermissionsOutcome, hash: string): PermissionsView | null {
  if (outcome.kind === 'unsupported') return null
  return outcome.kind === 'ready' && outcome.hash !== hash ? { kind: 'changed' } : outcome
}

export function usePermissions(saved: SavedGraph | null): Permissions {
  const [answer, setAnswer] = useState<{ key: string; outcome: PermissionsOutcome } | null>(null)
  // Raised to ask again: the engine runs again, or the person retries.
  const [round, setRound] = useState(0)
  const retry = useCallback(() => setRound((n) => n + 1), [])
  useEngineChanges((state) => {
    if (state === 'running') retry()
  })
  const grant = saved?.grant
  const key = saved ? JSON.stringify([saved.grant, saved.hash, round]) : null
  useEffect(() => {
    if (grant === undefined || key === null) return
    let current = true
    void graphPermissions(grant).then((outcome) => current && setAnswer({ key, outcome }))
    return () => {
      current = false
    }
  }, [grant, key])
  const unsupported = answer?.outcome.kind === 'unsupported'
  if (!saved || unsupported) return { view: null, pending: false, unsupported, retry }
  if (answer?.key !== key) return { view: answer ? { kind: 'checking' } : null, pending: true, unsupported, retry }
  return { view: viewOf(answer!.outcome, saved.hash), pending: false, unsupported, retry }
}
