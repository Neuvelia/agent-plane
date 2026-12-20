import { useCallback, useEffect, useRef, useState } from 'react'
import type { AgentChangeResult, AgentSettings } from '../types'
import { changeOutcome, restartOutcome, type RestartNotice, type RowAction, type RowFailure } from './agentConfig'
import { parseNames } from './recording'

/** A row's last failed change: which field and why. */
export interface RowNotice {
  id: string
  action: RowAction
  failure: RowFailure
}

export interface AgentSettingsState {
  /** Main's view (F2.14, `ap:agentSettings`); null until the first answer. */
  settings: AgentSettings | null
  loadFailed: boolean
  /** A change or restart is in flight; controls are aria-disabled meanwhile. */
  busy: boolean
  rowNotice: RowNotice | null
  restart: RestartNotice | null
  chooseBinary: (id: string) => void
  clearBinary: (id: string) => void
  saveModel: (id: string, text: string) => void
  saveNames: (id: string, text: string) => void
  restartEngine: () => void
  reload: () => void
}

/**
 * Settings, Agents as Electron main holds it (F2.14 requirements 1 to 6). Every
 * answer replaces the whole view with main's, so the screen after a refresh or
 * an app restart is the same as before it. `onRestarted` runs when the engine
 * restarted, so the caller reads `GET /capabilities` again (requirement 4).
 * Only ids, the model text and names cross the bridge (ADR-0062).
 */
export function useAgentSettings(onRestarted: () => void): AgentSettingsState {
  const [settings, setSettings] = useState<AgentSettings | null>(null)
  const [loadFailed, setLoadFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [rowNotice, setRowNotice] = useState<RowNotice | null>(null)
  const [restart, setRestart] = useState<RestartNotice | null>(null)
  const alive = useRef(true)
  const inFlight = useRef(false)

  const reload = useCallback(() => {
    // A bridge without the call (an older main) is a failed read, not a crash.
    Promise.resolve()
      .then(() => window.agentplane.agentSettings())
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

  /** Runs one bridge call at a time and settles the notices from its answer. */
  const run = async <T>(call: () => Promise<T>, settle: (result: T | null) => void) => {
    if (inFlight.current) return
    inFlight.current = true
    setBusy(true)
    setRowNotice(null)
    setRestart(null)
    const result = await call().catch(() => null)
    inFlight.current = false
    if (!alive.current) return
    setBusy(false)
    settle(result)
  }

  const change = (id: string, action: RowAction, call: () => Promise<AgentChangeResult>) =>
    void run(call, (result) => {
      if (result?.ok) setSettings(result.settings)
      const outcome = changeOutcome(result)
      if (outcome.kind === 'row') setRowNotice({ id, action, failure: outcome.failure })
      if (outcome.kind !== 'saved') return
      setRestart(outcome.restart)
      if (outcome.restart === 'applied') onRestarted()
    })

  const restartEngine = () =>
    void run(
      () => window.agentplane.restartEngine(),
      (result) => {
        if (result) setSettings(result.settings)
        const notice = restartOutcome(result)
        setRestart(notice)
        if (notice === 'applied') onRestarted()
      },
    )

  return {
    settings,
    loadFailed,
    busy,
    rowNotice,
    restart,
    chooseBinary: (id) => change(id, 'binary', () => window.agentplane.chooseAgentBinary(id)),
    clearBinary: (id) => change(id, 'binary', () => window.agentplane.clearAgentBinary(id)),
    saveModel: (id, text) => change(id, 'model', () => window.agentplane.setAgentModel(id, text.trim() === '' ? null : text.trim())),
    saveNames: (id, text) => change(id, 'names', () => window.agentplane.setAgentExtraNames(id, parseNames(text))),
    restartEngine,
    reload,
  }
}
