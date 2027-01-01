import { useCallback, useEffect, useRef, useState } from 'react'
import { getRun, resumeRun } from './api'
import { sameQuestion, type ResumeOutcome, type UncertainQuestion } from './resumeModel'

export type ResumePhase =
  | { kind: 'idle' }
  | { kind: 'sending' }
  /**
   * `left`: the stream has shown the run no longer interrupted since the answer.
   * `changed`: the question is asked again, because its answer was for another one.
   */
  | { kind: 'answered'; outcome: ResumeOutcome; left: boolean; changed?: boolean }

export interface RunResumeState {
  phase: ResumePhase
  /** Asks for a resume that runs no step with an unknown result again. */
  send: () => void
  /** The person agreed to what `asked` says; its steps run again only if the engine still says the same. */
  confirm: (asked: UncertainQuestion) => void
  /** Closes the question about uncertain steps without sending anything. */
  dismiss: () => void
}

/** Where a request stands, for a screen that must keep showing its run meanwhile. */
export type ResumeRequest = 'sending' | 'refused' | 'accepted'

/**
 * Reads the question again right before its steps are named: another client may
 * have resumed the run meanwhile and left another worktree behind.
 */
async function resumeConfirmed(runId: string, asked: UncertainQuestion): Promise<{ outcome: ResumeOutcome; changed: boolean }> {
  const now = await resumeRun(runId, [])
  if (now.kind !== 'uncertain') return { outcome: now, changed: false }
  if (!sameQuestion(asked, now)) return { outcome: now, changed: true }
  return { outcome: await resumeRun(runId, asked.nodes), changed: false }
}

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
  const ask = useCallback(
    (request: () => Promise<{ outcome: ResumeOutcome; changed: boolean }>) => {
      if (busy.current) return
      busy.current = true
      setPhase({ kind: 'sending' })
      onRequest?.('sending')
      void request().then(({ outcome, changed }) => {
        if (shown.current !== runId) return
        busy.current = false
        setPhase({ kind: 'answered', outcome, left: false, changed })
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
  const send = useCallback(() => ask(async () => ({ outcome: await resumeRun(runId, []), changed: false })), [ask, runId])
  const confirm = useCallback((asked: UncertainQuestion) => ask(() => resumeConfirmed(runId, asked)), [ask, runId])
  const dismiss = useCallback(() => setPhase({ kind: 'idle' }), [])
  return { phase, send, confirm, dismiss }
}
