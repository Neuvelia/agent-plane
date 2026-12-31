// @vitest-environment jsdom
// The first start shows the loader alone, then the app (the start-up loader).
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextPhase, STARTUP_EXIT_MS, STARTUP_MIN_SHOWN_MS, STARTUP_SWEEP_MS, useStartup } from '../src/startup'
import type { EngineStateName } from '../src/types'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

describe('nextPhase', () => {
  it('shows the loader for a first answer of starting and nothing for any other', () => {
    expect(nextPhase('waiting', 'starting')).toBe('shown')
    expect(nextPhase('waiting', 'running')).toBe('done')
    expect(nextPhase('waiting', 'stopped')).toBe('done')
    expect(nextPhase('waiting', 'recovering')).toBe('done')
  })
  it('gives way to the app, and its notice, when the engine stops during the wait', () => {
    expect(nextPhase('shown', 'stopped')).toBe('done')
    expect(nextPhase('shown', 'starting')).toBe('shown')
  })
})

let host: HTMLDivElement
let root: Root
let listeners: Set<(s: EngineStateName) => void>
let seen: string[]

function Probe() {
  seen.push(useStartup())
  return null
}

function boot(first: EngineStateName | 'recovering') {
  Object.assign(window, {
    tarmind: { engineState: async () => first, onEngineState: (l: (s: EngineStateName) => void) => (listeners.add(l), () => void listeners.delete(l)) },
  })
  return act(async () => root.render(<Probe />))
}
const phase = () => seen[seen.length - 1]
const emit = (s: EngineStateName) => act(async () => listeners.forEach((l) => l(s)))

beforeEach(() => {
  vi.useFakeTimers()
  listeners = new Set()
  seen = []
  host = document.createElement('div')
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  vi.useRealTimers()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(window, 'tarmind')
})

describe('useStartup', () => {
  it('is done at once without the desktop bridge', async () => {
    Reflect.deleteProperty(window, 'tarmind')
    await act(async () => root.render(<Probe />))
    expect(phase()).toBe('done')
  })

  it('is done at once when the engine already runs', async () => {
    await boot('running')
    expect(phase()).toBe('done')
  })

  it('holds the loader for the minimum time, covers it, then uncovers the app', async () => {
    await boot('starting')
    expect(phase()).toBe('shown')
    await act(async () => void vi.advanceTimersByTime(300))
    await emit('running')
    expect(phase()).toBe('shown')
    await act(async () => void vi.advanceTimersByTime(STARTUP_MIN_SHOWN_MS))
    expect(phase()).toBe('covering')
    await act(async () => void vi.advanceTimersByTime(STARTUP_SWEEP_MS))
    expect(phase()).toBe('leaving')
    await act(async () => void vi.advanceTimersByTime(STARTUP_EXIT_MS))
    expect(phase()).toBe('done')
  })

  it('starts to cover at once when the engine was slower than the minimum', async () => {
    await boot('starting')
    await act(async () => void vi.advanceTimersByTime(STARTUP_MIN_SHOWN_MS + 1000))
    await emit('running')
    await act(async () => void vi.advanceTimersByTime(0))
    expect(phase()).toBe('covering')
  })

  it('goes straight to the app under reduced motion', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    await boot('starting')
    await emit('running')
    await act(async () => void vi.advanceTimersByTime(STARTUP_MIN_SHOWN_MS))
    expect(phase()).toBe('done')
    expect(seen).not.toContain('covering')
  })

  it('does not bring the loader back when the engine stops during the minimum time', async () => {
    await boot('starting')
    await emit('running')
    await emit('stopped')
    expect(phase()).toBe('done')
    await act(async () => void vi.advanceTimersByTime(STARTUP_MIN_SHOWN_MS + STARTUP_SWEEP_MS))
    expect(phase()).toBe('done')
  })

  it('shows the app when the engine stops while it was starting', async () => {
    await boot('starting')
    await emit('stopped')
    expect(phase()).toBe('done')
  })

  it('ignores a restart after the first start', async () => {
    await boot('running')
    await emit('starting')
    expect(phase()).toBe('done')
  })
})
