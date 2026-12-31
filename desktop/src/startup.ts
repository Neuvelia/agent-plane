import { useEffect, useState } from 'react'
import type { EngineStateName } from './types'

// The first start of the app (the engine is still connecting): the person sees the loader and
// nothing else, then the app fades in. Only Electron main knows when the engine is there; the
// renderer is told its state (see engine.ts). A later restart is not a start: it is never a loader.

/**
 * waiting: the first answer has not come, nothing is drawn yet (the loader fades in after a short delay).
 * shown: the engine is starting, the loader is up and the app is not mounted.
 * leaving: the engine runs; the app is mounted and the loader fades out over it.
 * done: only the app.
 */
export type StartupPhase = 'waiting' | 'shown' | 'leaving' | 'done'

/** The loader stays at least this long once it is up, so it never reads as a flash. */
export const STARTUP_MIN_SHOWN_MS = 1400
/** How long the loader takes to fade out; the stylesheet uses the same figure. */
export const STARTUP_EXIT_MS = 500

type Answer = EngineStateName | 'recovering'

/** What the first answer, and the end of the wait, do to the phase. Pure. */
export function nextPhase(phase: StartupPhase, state: Answer): StartupPhase {
  if (phase === 'waiting') return state === 'starting' ? 'shown' : 'done'
  // A stop while waiting shows the app, which says the engine stopped and offers the restart.
  if (phase === 'shown' && (state === 'stopped' || state === 'recovering')) return 'done'
  return phase
}

export function startupAvailable(): boolean {
  return typeof window.tarmind?.engineState === 'function'
}

/** The phase of the first start. Without the Electron bridge (Storybook, tests) there is no start to wait for. */
export function useStartup(): StartupPhase {
  const [phase, setPhase] = useState<StartupPhase>(() => (startupAvailable() ? 'waiting' : 'done'))

  useEffect(() => {
    if (!startupAvailable()) return
    let alive = true
    let heard = false
    let phaseNow: StartupPhase = 'waiting'
    let shownAt = 0
    const timers = new Set<ReturnType<typeof setTimeout>>()
    const later = (ms: number, run: () => void) => {
      const id = setTimeout(() => {
        timers.delete(id)
        if (alive) run()
      }, ms)
      timers.add(id)
    }
    const move = (next: StartupPhase) => {
      phaseNow = next
      setPhase(next)
    }
    const hear = (state: Answer) => {
      if (phaseNow === 'shown' && state === 'running') {
        const wait = Math.max(0, STARTUP_MIN_SHOWN_MS - (Date.now() - shownAt))
        later(wait, () => {
          move('leaving')
          later(STARTUP_EXIT_MS, () => move('done'))
        })
        return
      }
      const next = nextPhase(phaseNow, state)
      if (next === phaseNow) return
      if (next === 'shown') shownAt = Date.now()
      move(next)
    }
    const unsubscribe = window.tarmind.onEngineState?.((state) => {
      heard = true
      hear(state)
    })
    window.tarmind.engineState().then(
      (state) => !heard && alive && hear(state),
      () => alive && move('done'),
    )
    return () => {
      alive = false
      unsubscribe?.()
      timers.forEach(clearTimeout)
    }
  }, [])

  return phase
}
