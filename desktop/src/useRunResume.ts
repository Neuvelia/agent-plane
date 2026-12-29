import { useCallback, useEffect, useRef, useState } from 'react'
import { getRun, resumeRun } from './api'
import type { ResumeOutcome } from './resumeModel'

export type ResumePhase =
  | { kind: 'idle' }
  | { kind: 'sending' }
  /** `left`: the stream has shown the run no longer interrupted since the answer. */
  | { kind: 'answered'; outcome: ResumeOutcome; left: boolean }

export interface RunResumeState {
  phase: ResumePhase
  /** Asks for a resume; `retry` holds the steps the person chose to run again, none by default. */
  send: (retry?: string[]) => void
  /** Closes the question about uncertain steps without sending anything. */
  dismiss: () => void
}

/** Where a request stands, for a screen that must keep showing its run meanwhile. */
export type ResumeRequest = 'sending' | 'refused' | 'accepted'

/**
 * View state of the Resume control (F3.3a). A request in flight blocks every
 * further send, so a double click sends one request. The run's status comes
 * from its events and the engine, never from here.
 */
export function useRunResume(runId: string, interrupted: boolean, onRefresh: () => void, onRequest?: (state: ResumeRequest) => void): RunResumeState {
  const [phase, setPhase] = useState<ResumePhase>({ kind: 'idle' })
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
  useEffect(() => {
    if (!interrupted) setPhase((p) => (p.kind === 'answered' && !p.left ? { ...p, left: true } : p))
  }, [interrupted])
  const send = useCallback(
    (retry: string[] = []) => {
      if (busy.current) return
      busy.current = true
      setPhase({ kind: 'sending' })
      onRequest?.('sending')
      void resumeRun(runId, retry).then((outcome) => {
        if (shown.current !== runId) return
        busy.current = false
        setPhase({ kind: 'answered', outcome, left: false })
        onRequest?.(outcome.kind === 'accepted' ? 'accepted' : 'refused')
        if (outcome.kind === 'accepted') return onRefresh()
        // Any other answer may mean the run moved on: follow it again if the engine says so.
        void getRun(runId).then(
          (d) => {
            if (shown.current === runId && d && d.run.status !== 'interrupted') onRefresh()
          },
          () => undefined,
        )
      })
    },
    [runId, onRefresh, onRequest],
  )
  const dismiss = useCallback(() => setPhase({ kind: 'idle' }), [])
  return { phase, send, dismiss }
}
