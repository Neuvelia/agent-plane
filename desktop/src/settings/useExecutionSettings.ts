import { useCallback, useEffect, useRef, useState } from 'react'
import { useEngineBack } from '../engine'
import type { ExecutionSettings } from '../types'
import { restartEngineOutcome, saveOutcome, steppedDefault, type ExecutionOutcome } from './executionModel'

export interface ExecutionSettingsState {
  /** Main's view (`ap:executionSettings`); null until the first answer. */
  settings: ExecutionSettings | null
  loadFailed: boolean
  /** A save or restart is in flight; the stepper is disabled meanwhile. */
  busy: boolean
  outcome: ExecutionOutcome | null
  /** Saves one step from `shown` at once (no Save button), like the Agents choices. */
  step: (shown: number, delta: 1 | -1) => void
  restartEngine: () => void
  reload: () => void
}

/**
 * Settings, Execution, "Default max concurrency" (F2.5i requirements 5 to 9) as
 * Electron main holds it. Every answer replaces the view with main's, so a
 * renderer reload shows the same value, notices and pending state. Only a
 * number crosses the bridge. `onRestarted` runs when the engine restarted, or
 * tried to and failed, so the caller reads `GET /capabilities` again.
 */
export function useExecutionSettings(onRestarted: () => void): ExecutionSettingsState {
  const [settings, setSettings] = useState<ExecutionSettings | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [outcome, setOutcome] = useState<ExecutionOutcome | null>(null)
  const alive = useRef(true)
  const inFlight = useRef(false)

  const reload = useCallback(() => {
    // A bridge without the call (an older main) is a failed read, not a crash.
    Promise.resolve()
      .then(() => window.agentplane.executionSettings())
      .then((s) => {
        if (!alive.current) return
        setSettings(s)
        setLoadFailed(false)
      })
      .catch(() => alive.current && setLoadFailed(true))
  }, [])

  useEffect(() => {
    alive.current = true
    reload()
    return () => {
      alive.current = false
    }
  }, [reload])

  // What the last save said about the engine is over once it runs again.
  useEngineBack(() => {
    setOutcome(null)
    reload()
  })

  /** One bridge call at a time; its outcome replaces the last one, then main's view is read again. */
  const run = async (call: () => Promise<ExecutionOutcome>) => {
    if (inFlight.current) return
    inFlight.current = true
    setBusy(true)
    setOutcome(null)
    const next = await call()
    inFlight.current = false
    if (!alive.current) return
    setBusy(false)
    setOutcome(next)
    reload()
    if (next.kind === 'restarted' || next.kind === 'failed') onRestarted()
  }

  const step = (shown: number, delta: 1 | -1) => {
    const cores = settings?.cores
    if (cores === null || cores === undefined) return
    const value = steppedDefault(shown, cores, delta)
    if (value === shown) return
    void run(() => Promise.resolve().then(() => window.agentplane.setMaxConcurrency(value)).then(saveOutcome, () => saveOutcome(null)))
  }

  const restartEngine = () => void run(() => Promise.resolve().then(() => window.agentplane.restartEngine()).then(restartEngineOutcome, () => restartEngineOutcome(null)))

  return { settings, loadFailed, busy, outcome, step, restartEngine, reload }
}
