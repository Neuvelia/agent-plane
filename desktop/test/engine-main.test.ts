// F2.5 requirement 11, the wiring in Electron main itself: main.cjs is loaded with a fake
// Electron and a fake engine process, and driven through its own IPC handlers.
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { EventEmitter } from 'node:events'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const nodeRequire = createRequire(import.meta.url)
const Module = nodeRequire('node:module')

const catalogue = readFileSync(join(__dirname, 'fixtures', 'adapters-catalogue.json'), 'utf8')

class Engine extends EventEmitter {
  pid = 1
  exitCode: number | null = null
  signalCode: string | null = null
  stdout = new EventEmitter()
  stderr = new EventEmitter()
  /** Told to end, it does not exit until the test says so. */
  holdExit = false
  stdin = { end: () => void (this.holdExit || queueMicrotask(() => this.exit(0))) }
  killed: string[] = []
  constructor(readonly args: string[]) {
    super()
  }
  announce() {
    this.stdout.emit('data', Buffer.from('{"port":1,"token":"t"}\n'))
  }
  exit(code: number) {
    if (this.exitCode !== null) return
    this.exitCode = code
    this.emit('exit', code)
  }
  kill(signal = 'SIGTERM') {
    this.killed.push(signal)
    queueMicrotask(() => this.exit(1))
    return true
  }
}

interface Main {
  engines: Engine[]
  sent: string[]
  quit: ReturnType<typeof vi.fn>
  invoke: <T = Record<string, unknown>>(channel: string, ...args: unknown[]) => Promise<T>
  emit: (event: string) => void
  /** The adapter table is read before every start; this lets it wait. */
  releaseCatalogue: () => void
  dir: string
  /** What the fake engine was sent, and what the page was told, in order. */
  log: unknown[][]
  /** What the system browser was asked to open. */
  opened: string[]
  /** Set, a request for a graph grant waits for it. */
  gate: { grants?: () => Promise<void> }
  /** The page was replaced. */
  navigate: () => void
}

const engineCount = (main: Main, n: number) => vi.waitFor(() => expect(main.engines).toHaveLength(n))

let cleanup: () => void = () => undefined
afterEach(() => cleanup())

function loadMain({ holdCatalogue = false } = {}): Main {
  const dir = mkdtempSync(join(tmpdir(), 'ap506-main-'))
  const binary = join(dir, 'tarmind')
  writeFileSync(binary, '')
  const handlers = new Map<string, (...a: unknown[]) => unknown>()
  const events = new Map<string, () => void>()
  const engines: Engine[] = []
  const sent: string[] = []
  const log: unknown[][] = []
  const opened: string[] = []
  const contents = new Map<string, () => void>()
  let grants = 0
  const gate: Main['gate'] = {}
  const windows: unknown[] = []
  const quit = vi.fn()
  let release = () => {}
  const held = holdCatalogue ? new Promise<void>((r) => (release = r)) : Promise.resolve()
  class Window {
    webContents = {
      send: (channel: string, value: string) => {
        if (channel === 'ap:engine') sent.push(value)
        log.push([channel, value])
      },
      on: (name: string, fn: () => void) => void contents.set(name, fn),
      setWindowOpenHandler: () => undefined,
      getURL: () => '',
    }
    constructor() {
      windows.push(this)
    }
    on() {}
    loadFile() {}
    isDestroyed() {
      return false
    }
    static getAllWindows = () => windows
    static getFocusedWindow = () => null
  }
  const electron = {
    app: { requestSingleInstanceLock: () => true, isPackaged: false, getPath: () => dir, getVersion: () => '0', whenReady: () => Promise.resolve(), on: (name: string, fn: () => void) => void events.set(name, fn), quit, dock: { setIcon: () => undefined } },
    BrowserWindow: Window,
    dialog: { showErrorBox: vi.fn(), showOpenDialog: async () => ({ canceled: false, filePaths: [join(dir, 'a.yaml')] }), showMessageBox: async () => ({ response: 1 }) },
    ipcMain: { handle: (name: string, fn: (...a: unknown[]) => unknown) => void handlers.set(name, fn), on: () => undefined },
    nativeTheme: { shouldUseDarkColors: false },
    shell: { openExternal: async (address: string) => void opened.push(address) },
  }
  const childProcess = {
    spawn: (_file: string, args: string[]) => {
      const engine = new Engine(args)
      if (args[0] === 'serve') engines.push(engine)
      else queueMicrotask(() => engine.emit('error', new Error('no shell here')))
      return engine
    },
    execFile: (_file: string, _args: string[], _options: unknown, done: (err: Error | null, out: string) => void) => void held.then(() => done(null, catalogue)),
  }
  const load = Module._load
  Module._load = (request: string, ...rest: unknown[]) => (request === 'electron' ? electron : /^(node:)?child_process$/.test(request) ? childProcess : load.call(Module, request, ...rest))
  const forget = () => {
    for (const key of Object.keys(nodeRequire.cache)) if (key.includes(join('desktop', 'electron'))) delete nodeRequire.cache[key]
  }
  const env = process.env.TARMIND_BIN
  process.env.TARMIND_BIN = binary
  writeFileSync(join(dir, 'a.yaml'), 'x')
  vi.stubGlobal('fetch', async (url: string, options?: { method?: string; body?: string }) => {
    const body = options?.body === undefined ? undefined : JSON.parse(options.body)
    log.push([options?.method, new URL(url).pathname, body])
    const granting = options?.method === 'POST' && url.endsWith('/graphs/grants')
    if (granting) await gate.grants?.()
    const answer = granting ? { grant: `engine${++grants}`, label: 'a.yaml', exists: true } : { runs: [] }
    return { status: granting ? 201 : 200, ok: true, text: async () => JSON.stringify(answer) }
  })
  forget()
  nodeRequire('../electron/main.cjs')
  cleanup = () => {
    Module._load = load
    forget()
    if (env === undefined) delete process.env.TARMIND_BIN
    else process.env.TARMIND_BIN = env
    vi.unstubAllGlobals()
    vi.useRealTimers()
    rmSync(dir, { recursive: true, force: true })
  }
  return {
    engines,
    sent,
    quit,
    invoke: async (channel, ...args) => (await handlers.get(channel)!({}, ...args)) as never,
    emit: (name) => events.get(name)!(),
    releaseCatalogue: () => release(),
    dir,
    log,
    opened,
    gate,
    navigate: () => contents.get('did-navigate')!(),
  }
}

async function started(main: Main) {
  await engineCount(main, 1)
  main.engines[0]!.announce()
  await vi.waitFor(async () => expect(await main.invoke('ap:engineState')).toBe('running'))
}
const died = async (main: Main) => {
  main.engines.at(-1)!.exit(2)
  await vi.waitFor(async () => expect(await main.invoke('ap:engineState')).toBe('stopped'))
}

describe('a billing page through the IPC of Electron main (F3.10b)', () => {
  it('opens the fixed address of a known ID and nothing for an address [F3.10b-AC1]', async () => {
    const main = loadMain()
    expect(await main.invoke('ap:openBillingPage', 'anthropic')).toBe(true)
    expect(await main.invoke('ap:openBillingPage', 'https://platform.claude.com/spending/billing')).toBe(false)
    expect(main.opened).toEqual(['https://platform.claude.com/spending/billing'])
  })
  it('sends the engine nothing [F3.10b-AC2]', async () => {
    const main = loadMain()
    await started(main)
    const before = main.log.length
    await main.invoke('ap:openBillingPage', 'openai')
    expect(main.log.slice(before)).toEqual([])
  })
})

describe('a setting saved during the first start', () => {
  it.each([
    ['before serve is spawned', true],
    ['before serve announces itself', false],
  ])('%s: waits as pending, starts no second engine and does not quit', async (_when, holdCatalogue) => {
    const main = loadMain({ holdCatalogue })
    await new Promise((r) => setImmediate(r)) // app ready: the first start has begun
    if (!holdCatalogue) await engineCount(main, 1)
    expect(await main.invoke('ap:setMaxConcurrency', 1)).toMatchObject({ ok: true, applied: 'pending' })
    expect(await main.invoke('ap:restartEngine')).toMatchObject({ ok: false, reason: 'busy' })
    main.releaseCatalogue()
    await started(main)
    expect(main.engines).toHaveLength(1)
    expect(main.quit).not.toHaveBeenCalled()
  })
})

describe('a setting saved while the engine is stopped', () => {
  it('is only saved; Restart engine starts the engine and it uses the value', async () => {
    const main = loadMain()
    await started(main)
    await died(main)
    expect(await main.invoke('ap:setMaxConcurrency', 1)).toMatchObject({ ok: true, applied: 'pending', reason: 'stopped' })
    expect(await main.invoke('ap:setAgentModel', 'opencode', 'a/b')).toMatchObject({ ok: true, applied: 'pending' })
    expect(await main.invoke('ap:engineState')).toBe('stopped')
    expect(main.engines).toHaveLength(1)
    const restart = main.invoke('ap:restartEngine')
    await engineCount(main, 2)
    expect(await main.invoke('ap:engineState')).toBe('recovering')
    main.engines[1]!.announce()
    expect(await restart).toMatchObject({ ok: true })
    expect(main.engines[1]!.args.join(' ')).toContain('--max-concurrency 1')
    expect(main.sent).toEqual(['running', 'stopped', 'starting', 'running'])
    // Saving the value the dead engine had is not "in use": nothing was restarted.
    await died(main)
    expect(await main.invoke('ap:setMaxConcurrency', 1)).toMatchObject({ applied: 'pending', reason: 'stopped' })
  })
})

describe('a setting saved while the engine is running', () => {
  it('starts the new engine only once the old one has exited, and never says "stopped"', async () => {
    const main = loadMain()
    await started(main)
    main.engines[0]!.holdExit = true
    const saved = main.invoke('ap:setMaxConcurrency', 1)
    await vi.waitFor(async () => expect(await main.invoke('ap:engineState')).toBe('starting'))
    // Every step of a start is answered by a fake, so a start that did not wait is over in a few turns.
    for (let turn = 0; turn < 20; turn++) await new Promise((r) => setImmediate(r))
    expect(main.engines).toHaveLength(1)
    main.engines[0]!.exit(0)
    await engineCount(main, 2)
    main.engines[1]!.announce()
    expect(await saved).toMatchObject({ ok: true, applied: 'restarted' })
    expect(main.sent).toEqual(['running', 'starting', 'running'])
  })
})

describe('the limit on a start', () => {
  it('does not apply to the first one, and ends a restart that never announces itself', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const main = loadMain()
    await engineCount(main, 1)
    await vi.advanceTimersByTimeAsync(10 * 60_000)
    expect(main.engines[0]!.killed).toEqual([])
    await started(main)
    await died(main)
    const restart = main.invoke('ap:restartEngine')
    await engineCount(main, 2)
    await vi.advanceTimersByTimeAsync(59_000)
    expect(main.engines[1]!.killed).toEqual([])
    await vi.advanceTimersByTimeAsync(1_000)
    expect(main.engines[1]!.killed).toEqual(['SIGKILL'])
    expect(await restart).toMatchObject({ ok: false, reason: 'failed' })
    expect(await main.invoke('ap:engineState')).toBe('stopped')
  })
})

describe('an open graph across a restart', () => {
  const restarted = async (main: Main) => {
    await died(main)
    const restart = main.invoke('ap:restartEngine')
    await engineCount(main, 2)
    return { restart } // wrapped: it ends only once the test lets the engine announce itself
  }

  it('is registered again before "running", and requests name the new grant (#505)', async () => {
    const main = loadMain()
    await started(main)
    const opened = await main.invoke<{ grant: string }>('ap:openGraph')
    const { restart } = await restarted(main)
    // Sent while the engine is still starting: it waits for the registration.
    const save = main.invoke('ap:request', 'PUT', '/graphs/save', { grant: opened.grant, base_hash: 'h', text: 't' })
    main.log.length = 0
    main.engines[1]!.announce()
    await restart
    await save
    const at = (match: (entry: unknown[]) => boolean) => main.log.findIndex(match)
    const registered = at((e) => e[1] === '/graphs/grants')
    expect(registered).toBeGreaterThanOrEqual(0)
    expect(at((e) => e[0] === 'ap:engine' && e[1] === 'running')).toBeGreaterThan(registered)
    expect(main.log.find((e) => e[1] === '/graphs/save')![2]).toMatchObject({ grant: 'engine2' })
    expect(main.log.some((e) => e[0] === 'ap:graphsLost')).toBe(false)
  })

  it('is started by its new grant', async () => {
    const main = loadMain()
    await started(main)
    const opened = await main.invoke<{ grant: string }>('ap:openGraph')
    const { restart } = await restarted(main)
    main.engines[1]!.announce()
    await restart
    await main.invoke('ap:request', 'POST', '/runs', { graph_grant: opened.grant, inputs: [] })
    expect(main.log.at(-1)).toEqual(['POST', '/runs', { graph_grant: 'engine2', inputs: [] }])
  })

  it('a graph being opened meanwhile waits until the restart is over', async () => {
    const main = loadMain()
    await started(main)
    await main.invoke('ap:openGraph')
    const gates: (() => void)[] = []
    main.gate.grants = () => new Promise((open) => gates.push(open))
    const opening = main.invoke<{ ok: boolean }>('ap:openGraph')
    await vi.waitFor(() => expect(gates).toHaveLength(1))
    const { restart } = await restarted(main)
    main.engines[1]!.announce()
    await vi.waitFor(() => expect(gates).toHaveLength(2)) // the graph already open
    gates[0]!() // the engine that is gone had answered
    for (let turn = 0; turn < 20; turn++) await new Promise((r) => setImmediate(r))
    expect(gates).toHaveLength(2)
    main.gate.grants = undefined
    gates[1]!()
    await restart
    expect(await opening).toMatchObject({ ok: true })
  })

  it('that did not come back is named before "running"', async () => {
    const main = loadMain()
    await started(main)
    const opened = await main.invoke<{ grant: string }>('ap:openGraph')
    const { restart } = await restarted(main)
    rmSync(join(main.dir, 'a.yaml'))
    mkdirSync(join(main.dir, 'a.yaml'))
    vi.stubGlobal('fetch', async () => ({ status: 422, ok: false, text: async () => '{}' }))
    main.log.length = 0
    main.engines[1]!.announce()
    await restart
    expect(main.log.filter((e) => e[0] === 'ap:graphsLost' || e[1] === 'running')).toEqual([['ap:graphsLost', [opened.grant]], ['ap:engine', 'running']])
  })

  it('is not registered once the page that held it was replaced', async () => {
    const main = loadMain()
    await started(main)
    await main.invoke('ap:openGraph')
    main.navigate()
    const { restart } = await restarted(main)
    main.log.length = 0
    main.engines[1]!.announce()
    await restart
    expect(main.log.some((e) => e[1] === '/graphs/grants')).toBe(false)
  })
})

describe('what leaves main', () => {
  it('a failed restart does not reach the renderer as an error naming the engine', async () => {
    const main = loadMain()
    await started(main)
    await died(main)
    const restart = main.invoke('ap:restartEngine')
    await engineCount(main, 2)
    main.engines[1]!.exit(1)
    expect(await restart).toMatchObject({ ok: false, reason: 'failed' })
    const error = await main.invoke('ap:request', 'GET', '/runs').then(
      () => null,
      (e: Error) => e.message,
    )
    expect(error).toBe('the tarmind sidecar is not running')
    expect(error).not.toContain(main.dir)
  })

  it('nothing is told about the engine once the app is quitting', async () => {
    const main = loadMain()
    await started(main)
    const before = [...main.sent]
    main.emit('will-quit')
    main.engines[0]!.exit(0)
    expect(main.sent).toEqual(before)
  })
})
