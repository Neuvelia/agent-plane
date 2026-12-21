import { useCallback, useEffect, useRef, useState } from 'react'
import { cancelRun } from './api'
import type { CancelPhase } from './cancelModel'

/** The person's steps through one cancel of `runId`: ask, confirm or step back, send once. */
export interface RunCancel {
  phase: CancelPhase
  ask: () => void
  back: () => void
  send: () => void
}

/**
 * View state of the Cancel control (ADR-0079). It holds only where the person
 * is and the engine's last answer; the run's status comes from its events. A
 * request in flight, or one the engine accepted, blocks every further send, so
 * a double click sends one request.
 */
export function useRunCancel(runId: string): RunCancel {
  const [phase, setPhase] = useState<CancelPhase>({ kind: 'idle' })
  const busy = useRef(false)
  // The run the control shows now; an answer about another run (or after unmount) is dropped.
  const shown = useRef<string | null>(runId)
  useEffect(() => {
    shown.current = runId
    busy.current = false
    setPhase({ kind: 'idle' })
    return () => {
      shown.current = null
    }
  }, [runId])
  const ask = useCallback(() => setPhase((p) => (p.kind === 'idle' || p.kind === 'answered' ? { kind: 'confirming' } : p)), [])
  const back = useCallback(() => setPhase((p) => (p.kind === 'confirming' ? { kind: 'idle' } : p)), [])
  const send = useCallback(() => {
    if (busy.current) return
    busy.current = true
    setPhase({ kind: 'sending' })
    void cancelRun(runId).then((outcome) => {
      // An accepted request stays the only one; any other answer may be tried again.
      if (shown.current !== runId) return
      busy.current = outcome.kind === 'requested'
      setPhase({ kind: 'answered', outcome })
    })
  }, [runId])
  return { phase, ask, back, send }
}
