import { useEffect, useState } from 'react'
import { listArtifacts } from './api'
import type { RunArtifact } from './types'

export type ArtifactsLoad = { kind: 'loading' } | { kind: 'failed' } | { kind: 'ready'; list: RunArtifact[] }

/**
 * The artifacts of a run as the engine lists them now (F3.5). Read from the
 * engine, never from component state, so a restarted app shows what the store
 * holds. `revision` changes when the step may have recorded a new artifact
 * (an attempt or the node finished); the list is then read again.
 */
export function useRunArtifacts(runId: string, revision: string): ArtifactsLoad {
  const [held, setHeld] = useState<{ key: string; load: ArtifactsLoad }>({ key: '', load: { kind: 'loading' } })
  const key = `${runId}\n${revision}`
  useEffect(() => {
    let alive = true
    listArtifacts(runId)
      .then((list) => alive && setHeld({ key, load: list ? { kind: 'ready', list } : { kind: 'failed' } }))
      .catch(() => alive && setHeld({ key, load: { kind: 'failed' } }))
    return () => {
      alive = false
    }
  }, [runId, key])
  // A list read for another run is never shown; a revision keeps the last list of the same run until the new one arrives.
  if (held.key === key) return held.load
  return held.key.startsWith(`${runId}\n`) ? held.load : { kind: 'loading' }
}
