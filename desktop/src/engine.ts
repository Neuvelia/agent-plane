import { useEffect, useRef, useState } from 'react'
import { en } from './i18n/en'
import type { EngineStateName } from './types'

// Whether the engine process is there (F2.5 requirement 11, #506). Electron
// main knows; the renderer is told one word and can ask for it after a reload.
// A restart happens only when the person asks.

/** A bridge call that rejected, in words: Electron's own message names the method and main's internals. */
export function bridgeMessage(e: unknown): string {
  const message = e instanceof Error ? e.message : ''
  return message === '' || message.startsWith('Error invoking remote method') ? en['engine.callFailed'] : message
}

/** Calls `changed` on every change of the engine's state, planned restarts included. */
export function useEngineChanges(changed: (state: EngineStateName) => void): void {
  const latest = useRef(changed)
  latest.current = changed
  useEffect(() => window.agentplane?.onEngineState?.((state) => latest.current(state)), [])
}

/** Calls `lost` with the graph handles the restarted engine did not take back (#505). */
export function useGraphsLost(lost: (grants: string[]) => void): void {
  const latest = useRef(lost)
  latest.current = lost
  useEffect(() => window.agentplane?.onGraphsLost?.((grants) => latest.current(grants)), [])
}

/** Calls `back` when the engine is running again after it was not, so a view can read it again. */
export function useEngineBack(back: () => void): void {
  // Main sends only changes, so every `running` ends a time without the engine, also
  // for a view that mounted during it and heard nothing before.
  useEngineChanges((state) => {
    if (state === 'running') back()
  })
}

export interface Engine {
  /** The engine stopped by itself (or a restart of it failed) and is not running again yet. */
  down: boolean
  /** A restart is under way. */
  busy: boolean
  /** The engine is being started, for any reason. */
  starting: boolean
  /** The last restart the person asked for did not work. */
  failed: boolean
  /** It was down and runs again; for the announcement. */
  restored: boolean
  restart: () => void
}

/** The shell's view of the engine. A planned restart (running, starting, running) is never `down`. */
export function useEngine(): Engine {
  const [state, setState] = useState<EngineStateName>('running')
  const [down, setDown] = useState(false)
  const [asking, setAsking] = useState(false)
  const [failed, setFailed] = useState(false)
  const [restored, setRestored] = useState(false)
  const wasDown = useRef(false)
  const inFlight = useRef(false)
  const heard = useRef(false)

  const apply = (next: EngineStateName | 'recovering') => {
    // 'recovering' is only ever the answer to a page that loaded during a restart after a stop.
    setState(next === 'recovering' ? 'starting' : next)
    if (next === 'recovering') {
      wasDown.current = true
      setDown(true)
    } else if (next === 'stopped') {
      wasDown.current = true
      setDown(true)
      setRestored(false)
    } else if (next === 'running' && wasDown.current) {
      wasDown.current = false
      setDown(false)
      setFailed(false)
      setRestored(true)
    }
  }
  useEngineChanges((next) => {
    heard.current = true
    apply(next)
  })
  // What it is now, for a page that loaded after the change. A change heard meanwhile wins.
  useEffect(() => {
    let alive = true
    window.agentplane?.engineState?.().then(
      (now) => alive && !heard.current && apply(now),
      () => undefined,
    )
    return () => {
      alive = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const restart = () => {
    if (inFlight.current || state === 'starting') return
    inFlight.current = true
    setAsking(true)
    setFailed(false)
    Promise.resolve()
      .then(() => window.agentplane.restartEngine())
      // 'busy' is another restart under way: the state says how that one ends.
      .then((r) => !r.ok && r.reason !== 'busy' && setFailed(true))
      .catch(() => setFailed(true))
      .finally(() => {
        inFlight.current = false
        setAsking(false)
      })
  }

  return { down, busy: asking || state === 'starting', starting: state === 'starting', failed, restored, restart }
}
