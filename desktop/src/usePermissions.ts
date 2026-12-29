import { useEffect, useRef, useState } from 'react'
import { graphPermissions } from './api'
import { useEngineChanges } from './engine'
import type { PermissionsOutcome } from './permissionsModel'

// F3.9c: the permissions of the text on screen. Requests wait for a pause, and
// only the answer about the current text is shown, so an older one never
// replaces a newer one and no state of other text stays on screen.

export const PERMISSIONS_DELAY_MS = 300

export type PermissionsView = Exclude<PermissionsOutcome, { kind: 'unsupported' }> | { kind: 'checking' }

/** Null while there is nothing to show: no text, no answer yet, or an engine without the route. */
export function usePermissions(text: string | null): PermissionsView | null {
  const [answer, setAnswer] = useState<{ text: string; outcome: PermissionsOutcome } | null>(null)
  // Raised when the engine is running again: it may answer differently now.
  const [engine, setEngine] = useState(0)
  const latest = useRef(0)
  useEngineChanges((state) => {
    if (state !== 'running') return
    setAnswer(null)
    setEngine((n) => n + 1)
  })
  useEffect(() => {
    if (text === null) return
    const mine = ++latest.current
    const timer = setTimeout(async () => {
      const outcome = await graphPermissions(text)
      if (mine === latest.current) setAnswer({ text, outcome })
    }, PERMISSIONS_DELAY_MS)
    return () => {
      clearTimeout(timer)
      latest.current++
    }
  }, [text, engine])
  if (text === null || !answer || answer.outcome.kind === 'unsupported') return null
  return answer.text === text ? answer.outcome : { kind: 'checking' }
}
