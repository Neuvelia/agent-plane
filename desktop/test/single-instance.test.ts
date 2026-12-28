import { readFileSync } from 'node:fs'
import { describe, expect, it, vi } from 'vitest'
import { claimSingleInstance } from '../electron/singleInstance.cjs'

function fakeApp(lock: boolean) {
  let second: ((...args: unknown[]) => void) | undefined
  const app = {
    requestSingleInstanceLock: vi.fn(() => lock),
    exit: vi.fn(),
    on: vi.fn((_event: 'second-instance', listener: (...args: unknown[]) => void) => {
      second = listener
    }),
    focus: vi.fn(),
  }
  return { app, secondStart: (...args: unknown[]) => second?.(...args) }
}

function fakeWindow({ minimized = false, destroyed = false } = {}) {
  const calls: string[] = []
  return {
    calls,
    isDestroyed: () => destroyed,
    isMinimized: () => minimized,
    restore: () => void calls.push('restore'),
    show: () => void calls.push('show'),
    focus: () => void calls.push('focus'),
  }
}

describe('single instance per user-data directory', () => {
  it('exits a second start with code 0 and listens to nothing', () => {
    const { app } = fakeApp(false)
    expect(claimSingleInstance({ app, windows: () => [], platform: 'linux' })).toBe(false)
    expect(app.exit).toHaveBeenCalledExactlyOnceWith(0)
    expect(app.on).not.toHaveBeenCalled()
  })

  it.each([
    ['a window', false, ['show', 'focus']],
    ['a minimised window', true, ['restore', 'show', 'focus']],
  ])('brings %s forward on a second start', (_name, minimized, calls) => {
    const { app, secondStart } = fakeApp(true)
    const win = fakeWindow({ minimized })
    expect(claimSingleInstance({ app, windows: () => [win], platform: 'linux' })).toBe(true)
    secondStart({}, ['--anything', '/elsewhere'], '/tmp')
    expect(win.calls).toEqual(calls)
    expect(app.exit).not.toHaveBeenCalled()
    expect(app.focus).not.toHaveBeenCalled()
  })

  it('also activates the app on macOS', () => {
    const { app, secondStart } = fakeApp(true)
    claimSingleInstance({ app, windows: () => [fakeWindow()], platform: 'darwin' })
    secondStart()
    expect(app.focus).toHaveBeenCalledExactlyOnceWith({ steal: true })
  })

  it.each([
    ['no window yet', []],
    ['a destroyed window', [fakeWindow({ destroyed: true })]],
  ])('does nothing with %s', (_name, windows) => {
    const { app, secondStart } = fakeApp(true)
    claimSingleInstance({ app, windows: () => windows, platform: 'darwin' })
    expect(secondStart).not.toThrow()
    expect(windows.flatMap((w) => w.calls)).toEqual([])
    expect(app.focus).not.toHaveBeenCalled()
  })

  // The order is the guarantee: whatever main does before the claim, a second start does too.
  it('is claimed by main before anything but Electron is loaded or run', () => {
    const main = readFileSync(new URL('../electron/main.cjs', import.meta.url), 'utf8')
    const claim = main.indexOf('if (!claimSingleInstance(')
    expect(claim).toBeGreaterThan(0)
    expect(main.slice(claim, main.indexOf('\n', claim))).toMatch(/\)\) return$/)
    const before = main.slice(0, claim).split('\n').filter((line) => line.trim() && !line.startsWith('//') && line !== "'use strict'")
    expect(before).toEqual([expect.stringContaining("require('electron')"), expect.stringContaining("require('./singleInstance.cjs')")])
  })

  // A blocked main process cannot answer a second start, which then kills it.
  it('has no blocking dialog in main', () => {
    const main = readFileSync(new URL('../electron/main.cjs', import.meta.url), 'utf8')
    expect(main).not.toMatch(/dialog\.show(ErrorBox|\w+Sync)\(/)
  })
})
