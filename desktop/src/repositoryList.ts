import { useEffect, useState } from 'react'
import { useEngineBack } from './engine'
import type { RepositoryEntry } from './types'

// The F2.13 repository list as the places that choose a workspace read it (the
// inspector, the template picker and setup's first-graph step). It goes through
// the id-only bridge call; a path is display text and becomes the value of an
// edit only when the person chooses it (ADR-0063, spec requirement 8).

/** The repository list, read on mount and again when the window regains focus. Null while unread or unreadable. */
export function useListedRepositories(): RepositoryEntry[] | null {
  const [items, setItems] = useState<RepositoryEntry[] | null>(null)
  const [restarts, setRestarts] = useState(0)
  useEngineBack(() => setRestarts((n) => n + 1))
  useEffect(() => {
    let live = true
    let n = 0
    const load = () => {
      const seq = ++n
      // Through a promise, so a bridge that cannot answer (or has no such method) only leaves the list unread.
      Promise.resolve()
        .then(() => window.agentplane.repositories())
        .then((l) => seq === n && live && setItems(l.items))
        .catch(() => undefined)
    }
    load()
    window.addEventListener('focus', load)
    return () => {
      live = false
      window.removeEventListener('focus', load)
    }
  }, [restarts])
  return items
}

/** The entries that may be offered as a workspace: only `ready` ones (spec requirement 11, AC5). */
export const readyRepositories = (items: readonly RepositoryEntry[] | null): RepositoryEntry[] => (items ?? []).filter((e) => e.status === 'ready')

/** The canonical root of the chosen entry while it is ready; null for "Choose later" or an entry that is gone or no longer ready. */
export function readyRoot(items: readonly RepositoryEntry[] | null, id: string): string | null {
  return readyRepositories(items).find((e) => e.id === id)?.path ?? null
}
