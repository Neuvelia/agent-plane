import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { claimSingleInstance } from '../electron/singleInstance.cjs'

function fakeApp(...answers: boolean[]) {
  let second: ((...args: unknown[]) => void) | undefined
  const app = {
    requestSingleInstanceLock: vi.fn(() => (answers.length > 1 ? answers.shift()! : answers[0]!)),
    getPath: vi.fn(() => '/data/app'),
    whenReady: vi.fn(() => Promise.resolve()),
    exit: vi.fn(),
    on: vi.fn((_event: 'second-instance', listener: (...args: unknown[]) => void) => {
      second = listener
    }),
    focus: vi.fn(),
  }
  return { app, secondStart: (...args: unknown[]) => second?.(...args) }
}

const fail = (code: string) => (): never => {
  throw Object.assign(new Error(code), { code })
}
/** This process is 100 on host `my-host`; pid 7 runs, pid 8 is another person's, pid 9 is gone. */
function fakeSystem(readlink: () => string) {
  return {
    readlink: vi.fn<(file: string) => string>(readlink),
    hostname: () => 'my-host',
    pid: 100,
    kill: (pid: number) => (pid === 9 ? fail('ESRCH')() : pid === 8 ? fail('EPERM')() : true),
  }
}

const dialog = { showErrorBox: vi.fn() }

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
  it.each([
    ['a running app', () => 'my-host-7'],
    ["another person's app", () => 'my-host-8'],
    ['another computer', () => 'their-host-9'],
    ['a lock that does not parse', () => 'nonsense'],
    ['a lock that cannot be read', fail('EIO')],
  ])('exits a second start with code 0 when the lock belongs to %s', (_name, readlink) => {
    const { app } = fakeApp(false)
    const system = fakeSystem(readlink)
    expect(claimSingleInstance({ app, dialog, windows: () => [], platform: 'linux', system })).toBe(false)
    expect(app.exit).toHaveBeenCalledExactlyOnceWith(0)
    expect(app.on).not.toHaveBeenCalled()
    expect(system.readlink).toHaveBeenCalledWith(join('/data/app', 'SingletonLock'))
  })

  it.each([
    ['there is no lock', fail('ENOENT')],
    ['the lock is a plain file', fail('EINVAL')],
    ['the directory is a file', fail('ENOTDIR')],
    ['its process is gone', () => 'my-host-9'],
    ['it names this process', () => 'my-host-100'],
  ])('goes on when the lock cannot be taken and %s', (_name, readlink) => {
    const { app } = fakeApp(false)
    expect(claimSingleInstance({ app, dialog, windows: () => [], platform: 'linux', system: fakeSystem(readlink) })).toBe(true)
    expect(app.exit).not.toHaveBeenCalled()
  })

  it.each(['EACCES', 'EPERM'])('shows an error and exits 1 when the directory cannot be looked into (%s)', async (code) => {
    const { app } = fakeApp(false)
    dialog.showErrorBox.mockClear()
    expect(claimSingleInstance({ app, dialog, windows: () => [], platform: 'linux', system: fakeSystem(fail(code)) })).toBe(false)
    // Not before `ready`: Linux would only print it.
    expect(dialog.showErrorBox).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(app.exit).toHaveBeenCalledExactlyOnceWith(1))
    expect(dialog.showErrorBox).toHaveBeenCalledExactlyOnceWith('AgentPlane cannot open its data folder', expect.stringContaining('/data/app'))
    expect(app.on).not.toHaveBeenCalled()
  })

  it('takes the lock on the second try when its holder has just quit', () => {
    const { app } = fakeApp(false, true)
    expect(claimSingleInstance({ app, dialog, windows: () => [], platform: 'linux', system: fakeSystem(fail('ENOENT')) })).toBe(true)
    expect(app.requestSingleInstanceLock).toHaveBeenCalledTimes(2)
    expect(app.exit).not.toHaveBeenCalled()
  })

  it.each(['darwin', 'win32'])('takes a refused lock as held on %s', (platform) => {
    const { app } = fakeApp(false)
    expect(claimSingleInstance({ app, dialog, windows: () => [], platform, system: fakeSystem(fail('ENOENT')) })).toBe(false)
    expect(app.exit).toHaveBeenCalledExactlyOnceWith(0)
  })

  it.each([
    ['a window', false, ['show', 'focus']],
    ['a minimised window', true, ['restore', 'show', 'focus']],
  ])('brings %s forward on a second start', (_name, minimized, calls) => {
    const { app, secondStart } = fakeApp(true)
    const win = fakeWindow({ minimized })
    expect(claimSingleInstance({ app, dialog, windows: () => [win], platform: 'linux' })).toBe(true)
    secondStart({}, ['--anything', '/elsewhere'], '/tmp')
    expect(win.calls).toEqual(calls)
    expect(app.exit).not.toHaveBeenCalled()
    expect(app.focus).not.toHaveBeenCalled()
  })

  it('also activates the app on macOS', () => {
    const { app, secondStart } = fakeApp(true)
    claimSingleInstance({ app, dialog, windows: () => [fakeWindow()], platform: 'darwin' })
    secondStart()
    expect(app.focus).toHaveBeenCalledExactlyOnceWith({ steal: true })
  })

  it.each([
    ['no window yet', []],
    ['a destroyed window', [fakeWindow({ destroyed: true })]],
  ])('does nothing with %s', (_name, windows) => {
    const { app, secondStart } = fakeApp(true)
    claimSingleInstance({ app, dialog, windows: () => windows, platform: 'darwin' })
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
