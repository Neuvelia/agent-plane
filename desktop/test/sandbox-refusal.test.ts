// REL1 (ADR-0098): a packaged app refuses to start when the environment asks for no sandbox.
// The module by itself, then main.cjs loaded with a fake Electron to show what never happens.
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { refuseNoSandboxEnvironment } from '../electron/sandboxRefusal.cjs'

const nodeRequire = createRequire(import.meta.url)
const Module = nodeRequire('node:module')

function refuse({ packaged = true, env = {}, argv = ['tarmind-desktop'], shown = () => Promise.resolve() as Promise<unknown> } = {}) {
  const exit = vi.fn()
  const showMessageBox = vi.fn(shown)
  const log = vi.fn()
  const app = { isPackaged: packaged, whenReady: () => Promise.resolve(), exit }
  const refused = refuseNoSandboxEnvironment({ app, dialog: { showMessageBox }, env, argv, log })
  return { refused, exit, showMessageBox, log }
}

const asking = { ELECTRON_DISABLE_SANDBOX: '1' }

describe('a start when the environment asks for no sandbox', () => {
  // roadmap: REL1-AC19
  it.each([
    ['with a value', '1'],
    ['with an empty value', ''],
    ['with the value 0', '0'],
  ])('[REL1-AC19] is refused by a packaged app when the variable is set %s', async (_name, value) => {
    const run = refuse({ env: { ELECTRON_DISABLE_SANDBOX: value } })
    expect(run.refused).toBe(true)
    await vi.waitFor(() => expect(run.exit).toHaveBeenCalledExactlyOnceWith(1))
    expect(run.showMessageBox).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ type: 'error', detail: expect.stringContaining('ELECTRON_DISABLE_SANDBOX') }))
    expect(run.log).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('ELECTRON_DISABLE_SANDBOX'))
  })

  it('[REL1-AC19] exits only after the person has seen the error, and also when it cannot be shown', async () => {
    let close = () => {}
    const open = refuse({ env: asking, shown: () => new Promise<void>((resolve) => (close = resolve)) })
    await vi.waitFor(() => expect(open.showMessageBox).toHaveBeenCalled())
    expect(open.exit).not.toHaveBeenCalled()
    close()
    await vi.waitFor(() => expect(open.exit).toHaveBeenCalledWith(1))
    const failing = refuse({ env: asking, shown: () => Promise.reject(new Error('no display')) })
    await vi.waitFor(() => expect(failing.exit).toHaveBeenCalledWith(1))
  })

  it.each([
    ['a checkout', { packaged: false, env: asking }],
    ['a start without the variable', { env: {} }],
    ['a start on which the person names the switch', { env: asking, argv: ['tarmind-desktop', '--no-sandbox'] }],
  ])('[REL1-AC19] lets %s go on', (_name, options) => {
    const run = refuse(options)
    expect(run.refused).toBe(false)
    expect(run.showMessageBox).not.toHaveBeenCalled()
    expect(run.exit).not.toHaveBeenCalled()
  })

  it('[REL1-AC19] does not take an argument after -- for the switch', () => {
    expect(refuse({ env: asking, argv: ['tarmind-desktop', '--', '--no-sandbox'] }).refused).toBe(true)
  })
})

describe('main of a refused start', () => {
  const variable = process.env.ELECTRON_DISABLE_SANDBOX
  const load = Module._load
  const forget = () => {
    for (const key of Object.keys(nodeRequire.cache)) if (key.includes(join('desktop', 'electron'))) delete nodeRequire.cache[key]
  }
  afterEach(() => {
    Module._load = load
    forget()
    if (variable === undefined) delete process.env.ELECTRON_DISABLE_SANDBOX
    else process.env.ELECTRON_DISABLE_SANDBOX = variable
  })

  // roadmap: REL1-AC19
  it('[REL1-AC19] creates no window, takes no request and starts no process, and keeps the spellchecker rule', async () => {
    const events: string[] = []
    const exit = vi.fn()
    const window = vi.fn()
    const handle = vi.fn()
    const start = vi.fn()
    const electron = {
      app: { isPackaged: true, requestSingleInstanceLock: () => true, on: (name: string) => void events.push(name), whenReady: () => Promise.resolve(), exit, getPath: () => '', getVersion: () => '0' },
      BrowserWindow: window,
      dialog: { showMessageBox: async () => ({ response: 0 }) },
      ipcMain: { handle, on: handle },
      nativeTheme: {},
    }
    const childProcess = { spawn: start, execFile: start }
    Module._load = (request: string, ...rest: unknown[]) => (request === 'electron' ? electron : /^(node:)?child_process$/.test(request) ? childProcess : load.call(Module, request, ...rest))
    process.env.ELECTRON_DISABLE_SANDBOX = '1'
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    forget()
    nodeRequire('../electron/main.cjs')
    await vi.waitFor(() => expect(exit).toHaveBeenCalledWith(1))
    expect(window).not.toHaveBeenCalled()
    expect(handle).not.toHaveBeenCalled()
    expect(start).not.toHaveBeenCalled()
    expect(events).toEqual(process.platform === 'darwin' ? ['second-instance'] : ['second-instance', 'session-created'])
    log.mockRestore()
  })
})
