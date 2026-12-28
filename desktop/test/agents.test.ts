import { mkdirSync, mkdtempSync, readFileSync, readdirSync, statSync, writeFileSync } from 'node:fs'
import * as fs from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { MAX_FILE_BYTES, loadConfig, parseCatalogue, readCatalogue, saveConfig } from '../electron/agents.cjs'
import { createAgentSettings } from '../electron/agentSettings.cjs'
import { absPath } from './absPath'

// Recorded from `agentplane adapters --json` (cmd/agentplane/adapterscmd.go): names only.
const CATALOGUE_JSON = readFileSync(join(__dirname, 'fixtures', 'adapters-catalogue.json'), 'utf8')
const catalogue = parseCatalogue(CATALOGUE_JSON)!
const MARKER = 'sk-marker-7f3c1e'
const ALL_IDS = ['codex', 'claude', 'cursor-agent', 'gemini', 'grok', 'copilot', 'opencode']

function tempFile() {
  return join(mkdtempSync(join(tmpdir(), 'ap-agents-')), 'sub', 'agents.json')
}

function writeDoc(file: string, doc: unknown) {
  mkdirSync(dirname(file), { recursive: true })
  writeFileSync(file, typeof doc === 'string' ? doc : JSON.stringify(doc))
}

function settings(opts: { file?: string; picks?: (string | undefined)[]; env?: Record<string, string> } = {}) {
  const file = opts.file ?? tempFile()
  const picks = [...(opts.picks ?? [])]
  const s = createAgentSettings(file, {
    env: opts.env ?? {},
    pickBinary: async () => {
      const next = picks.shift()
      return next === undefined ? { canceled: true, filePaths: [] } : { canceled: false, filePaths: [next] }
    },
  })
  s.setCatalogue(catalogue)
  return { s, file }
}

describe('agents.json (F2.14 requirement 2)', () => {
  it('[F2.14-AC1] loads a valid file', () => {
    const file = tempFile()
    writeDoc(file, { version: 1, adapters: { claude: { path: absPath('/opt/claude'), env: ['HOME', 'HOME'] }, opencode: { path: absPath('/opt/oc'), model: 'anthropic/claude' } } })
    expect(loadConfig(file)).toEqual({ ignored: false, config: { adapters: { claude: { path: absPath('/opt/claude'), env: ['HOME'] }, opencode: { path: absPath('/opt/oc'), model: 'anthropic/claude' } } } })
  })

  it('[F2.14-AC1] a missing file is nothing configured and not reported as ignored', () => {
    expect(loadConfig(tempFile())).toEqual({ ignored: false, config: { adapters: {} } })
  })

  it('[F2.14-AC1] rejects the whole file for an unknown key, a wrong type or an invalid entry', () => {
    const names17 = Array.from({ length: 17 }, (_, i) => `V${i}`)
    const bad: unknown[] = [
      'not json',
      [],
      { version: 2, adapters: {} },
      { version: 1 },
      { version: 1, adapters: {}, extra: true },
      { version: 1, adapters: { claude: { path: absPath('/opt/claude'), key: MARKER } } },
      { version: 1, adapters: { claude: { path: 7 } } },
      { version: 1, adapters: { claude: { path: 'bin/claude' } } },
      { version: 1, adapters: { claude: { path: absPath('/opt/cl\0aude') } } },
      { version: 1, adapters: { claude: { path: absPath('/' + 'a'.repeat(4096)) } } },
      { version: 1, adapters: { claude: { env: names17 } } },
      { version: 1, adapters: { claude: { env: ['A=B'] } } },
      { version: 1, adapters: { claude: { env: 'HOME' } } },
      { version: 1, adapters: { claude: { model: '' } } },
      { version: 1, adapters: { 'Bad Id': { path: absPath('/opt/x') } } },
      { version: 1, adapters: { claude: null } },
    ]
    for (const doc of bad) {
      const file = tempFile()
      writeDoc(file, doc)
      expect(loadConfig(file), JSON.stringify(doc)).toEqual({ ignored: true, config: { adapters: {} } })
    }
  })

  it('[F2.14-AC1] rejects an oversized file without parsing it', () => {
    const file = tempFile()
    writeDoc(file, JSON.stringify({ version: 1, adapters: {} }) + ' '.repeat(MAX_FILE_BYTES))
    expect(loadConfig(file).ignored).toBe(true)
  })

  it('[F2.14-AC1] ignores a file naming an adapter outside the engine table or a model on a row without one', () => {
    for (const adapters of [{ gone: { path: absPath('/opt/gone') } }, { claude: { path: absPath('/opt/claude'), model: 'x/y' } }]) {
      const file = tempFile()
      writeDoc(file, { version: 1, adapters })
      const { s } = settings({ file })
      expect(s.view().ignored).toBe(true)
      expect(s.config()).toEqual({ adapters: {} })
    }
  })

  it('[F2.14-AC1] writes with mode 0600 through a temporary file and leaves no temporary file', () => {
    const file = tempFile()
    expect(saveConfig(file, { adapters: { claude: { path: absPath('/opt/claude') } } })).toBe(true)
    expect(JSON.parse(readFileSync(file, 'utf8'))).toEqual({ version: 1, adapters: { claude: { path: absPath('/opt/claude') } } })
    if (process.platform !== 'win32') expect(statSync(file).mode & 0o777).toBe(0o600)
    expect(readdirSync(dirname(file))).toEqual(['agents.json'])
  })

  it.skipIf(process.platform === 'win32')('[F2.14-AC1] a stale temporary file with a wider mode does not widen the written file', () => {
    const file = tempFile()
    mkdirSync(dirname(file), { recursive: true })
    writeFileSync(`${file}.${process.pid}.tmp`, 'stale', { mode: 0o644 })
    expect(saveConfig(file, { adapters: { claude: { path: absPath('/opt/claude') } } })).toBe(true)
    expect(statSync(file).mode & 0o777).toBe(0o600)
    expect(readdirSync(dirname(file))).toEqual(['agents.json'])
  })

  it('[F2.14-AC1] a file that grew past the bound after the size check is ignored', () => {
    const file = tempFile()
    writeDoc(file, { version: 1, adapters: {} })
    const growing = { ...fs, readFileSync: () => JSON.stringify({ version: 1, adapters: {} }) + ' '.repeat(MAX_FILE_BYTES) } as unknown as typeof fs
    expect(loadConfig(file, growing).ignored).toBe(true)
  })

  it('[F2.14-AC1] a failed write keeps the previous file and removes the temporary one', () => {
    const file = tempFile()
    saveConfig(file, { adapters: { claude: { path: absPath('/opt/old') } } })
    const failing = { ...fs, renameSync: () => { throw new Error('disk full') } } as unknown as typeof fs
    expect(saveConfig(file, { adapters: { claude: { path: absPath('/opt/new') } } }, failing)).toBe(false)
    expect(JSON.parse(readFileSync(file, 'utf8')).adapters.claude.path).toBe(absPath('/opt/old'))
    expect(readdirSync(dirname(file))).toEqual(['agents.json'])
  })

  it('[F2.14-AC1] refuses to write an invalid configuration', () => {
    const file = tempFile()
    expect(saveConfig(file, { adapters: { claude: { path: 'relative' } } })).toBe(false)
    expect(() => statSync(file)).toThrow()
  })
})

describe('Settings, Agents in main (F2.14 requirements 1 and 5)', () => {
  it('[F2.14-AC1] sets, changes and clears a binary through the native dialog', async () => {
    const { s, file } = settings({ picks: [absPath('/opt/a/claude'), absPath('/opt/b/claude-2')] })
    expect(await s.chooseBinary('claude')).toEqual({ ok: true })
    expect(s.view().adapters.find((r) => r.id === 'claude')).toMatchObject({ file: 'claude', source: 'chosen' })
    expect(await s.chooseBinary('claude')).toEqual({ ok: true })
    expect(JSON.parse(readFileSync(file, 'utf8')).adapters.claude).toEqual({ path: absPath('/opt/b/claude-2') })
    expect(s.clearBinary('claude')).toEqual({ ok: true })
    expect(s.view().adapters.find((r) => r.id === 'claude')).toMatchObject({ file: null, source: 'none' })
    expect(JSON.parse(readFileSync(file, 'utf8'))).toEqual({ version: 1, adapters: {} })
  })

  it('[F2.14-AC1] a cancelled dialog, a relative choice or an unknown id changes nothing', async () => {
    const { s, file } = settings({ picks: [undefined, 'relative/claude'] })
    expect(await s.chooseBinary('claude')).toEqual({ ok: false, reason: 'cancelled' })
    expect(await s.chooseBinary('claude')).toEqual({ ok: false, reason: 'invalid' })
    expect(await s.chooseBinary('/opt/evil')).toEqual({ ok: false, reason: 'unknown_adapter' })
    expect(s.clearBinary(7)).toEqual({ ok: false, reason: 'unknown_adapter' })
    expect(() => statSync(file)).toThrow()
  })

  it('[F2.14-AC1] the model is stored only for the row with an option and is cleared by an empty value', () => {
    const { s } = settings()
    expect(s.setModel('claude', 'x/y')).toEqual({ ok: false, reason: 'no_option' })
    expect(s.setModel('opencode', 'anthropic/claude-sonnet')).toEqual({ ok: true })
    expect(s.view().adapters.find((r) => r.id === 'opencode')).toMatchObject({ model: 'anthropic/claude-sonnet', option: { placeholder: 'PROVIDER/MODEL' } })
    expect(s.setModel('opencode', 42)).toEqual({ ok: false, reason: 'invalid' })
    expect(s.setModel('opencode', '')).toEqual({ ok: true })
    expect(s.view().adapters.find((r) => r.id === 'opencode')!.model).toBeNull()
  })

  it('[F2.14-AC1] extra names follow the recording rule: at most 16 plain names', () => {
    const { s } = settings()
    expect(s.setExtraNames('codex', ['HOME', 'HOME', 'CODEX_HOME'])).toEqual({ ok: true })
    expect(s.view().adapters.find((r) => r.id === 'codex')!.extraNames).toEqual(['HOME', 'CODEX_HOME'])
    for (const names of [['A B'], ['1X'], Array.from({ length: 17 }, (_, i) => `V${i}`), 'HOME', [7]]) {
      expect(s.setExtraNames('codex', names), JSON.stringify(names)).toEqual({ ok: false, reason: 'invalid' })
    }
  })

  it('[F2.14-AC1] a change to an ignored file starts from nothing and clears the notice', async () => {
    const file = tempFile()
    writeDoc(file, 'corrupt')
    const { s } = settings({ file, picks: [absPath('/opt/claude')] })
    expect(s.view().ignored).toBe(true)
    expect(await s.chooseBinary('claude')).toEqual({ ok: true })
    expect(s.view().ignored).toBe(false)
    expect(JSON.parse(readFileSync(file, 'utf8'))).toEqual({ version: 1, adapters: { claude: { path: absPath('/opt/claude') } } })
  })

  it('[F2.14-AC4] [F1.2b-AC14] the view carries names and set flags, never a path or a value', async () => {
    const { s, file } = settings({ picks: [absPath('/secret/dir/claude')], env: { ANTHROPIC_API_KEY: MARKER, HOME: '/home/someone' } })
    expect(await s.chooseBinary('claude')).toEqual({ ok: true })
    s.setExtraNames('claude', ['HOME', 'UNSET_NAME'])
    const view = s.view()
    expect(view.adapters.find((r) => r.id === 'claude')!.env).toEqual([
      { name: 'ANTHROPIC_API_KEY', set: true },
      { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false },
      { name: 'HOME', set: true },
      { name: 'UNSET_NAME', set: false },
    ])
    const text = JSON.stringify(view)
    // The view is searched as JSON text, where a backslash is doubled.
    for (const forbidden of [MARKER, '/home/someone', JSON.stringify(absPath('/secret/dir')).slice(1, -1)]) expect(text).not.toContain(forbidden)
    expect(readFileSync(file, 'utf8')).not.toContain(MARKER)
  })

  it('[F2.14-AC1] a change saved after a start read its configuration still applies after restart', () => {
    const { s } = settings()
    expect(s.setExtraNames('claude', ['HOME'])).toEqual({ ok: true })
    const used = s.config()
    s.markPending()
    expect(s.setExtraNames('claude', ['HOME', 'USER'])).toEqual({ ok: true })
    s.started([], used)
    expect(s.view().pending).toBe(true)
    s.started([], s.config())
    expect(s.view().pending).toBe(false)
  })

  it('[F2.14-AC1] nothing is listed before the engine table is read, and a failed read is reported', () => {
    const file = tempFile()
    const s = createAgentSettings(file, { env: {}, pickBinary: async () => ({ canceled: true, filePaths: [] }) })
    expect(s.view()).toEqual({ catalogue: 'unread', ignored: false, pending: false, adapters: [] })
    s.setCatalogue(null)
    expect(s.view().catalogue).toBe('failed')
    expect(s.setExtraNames('claude', [])).toEqual({ ok: false, reason: 'unknown_adapter' })
  })
})

describe('adapter table from the engine (ADR-0062 decision 2)', () => {
  it('parses the version 1 document in table order', () => {
    expect(catalogue.map((r) => r.id)).toEqual(ALL_IDS)
    expect(catalogue[6]).toEqual({ id: 'opencode', display: 'OpenCode', binFlag: 'opencode-bin', option: { flag: 'opencode-model', placeholder: 'PROVIDER/MODEL' }, providerEnv: [] })
  })

  it('rejects another version or a malformed row as a whole', () => {
    const row = { id: 'claude', display: 'Claude Code', bin_flag: 'claude-bin', option: null, provider_env: ['ANTHROPIC_API_KEY'] }
    for (const doc of [
      'nope',
      { version: 2, adapters: [row] },
      { version: 1, adapters: [{ ...row, bin_flag: 'other-bin' }] },
      { version: 1, adapters: [{ ...row, provider_env: ['A=B'] }] },
      { version: 1, adapters: [{ ...row, option: { flag: '--x', placeholder: 'P' } }] },
      { version: 1, adapters: [row, row] },
    ]) {
      expect(parseCatalogue(typeof doc === 'string' ? doc : JSON.stringify(doc)), JSON.stringify(doc)).toBeNull()
    }
  })

  it('runs the binary with an empty environment, a 10 s bound and a 64 KiB cap', async () => {
    const calls: unknown[][] = []
    const execFile = ((file: string, args: string[], options: unknown, done: (err: Error | null, out: string) => void) => {
      calls.push([file, args, options])
      done(null, CATALOGUE_JSON + '\n')
    }) as never
    expect((await readCatalogue('/opt/agentplane', { execFile }))!.map((r) => r.id)).toEqual(ALL_IDS)
    expect(calls).toEqual([['/opt/agentplane', ['adapters', '--json'], { env: {}, timeout: 10_000, maxBuffer: 64 * 1024, windowsHide: true }]])
  })

  it('a failure, a timeout or an output over the cap reads as no table', async () => {
    for (const err of [new Error('spawn ENOENT'), Object.assign(new Error('timed out'), { killed: true, signal: 'SIGTERM' }), Object.assign(new Error('maxBuffer'), { code: 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER' })]) {
      const execFile = ((_f: string, _a: string[], _o: unknown, done: (err: Error | null, out: string) => void) => done(err, '')) as never
      expect(await readCatalogue('/opt/agentplane', { execFile })).toBeNull()
    }
    const throwing = (() => { throw new Error('EACCES') }) as never
    expect(await readCatalogue('/opt/agentplane', { execFile: throwing })).toBeNull()
  })
})

describe('agent bridge (F2.14 requirement 6)', () => {
  it('[F2.14-AC1] the preload exposes seven agent methods that pass ids, names and models only', () => {
    const invoked: unknown[][] = []
    type Fn = (...a: unknown[]) => unknown
    let api = {} as Record<string, Fn>
    const fake = {
      contextBridge: { exposeInMainWorld: (_name: string, value: typeof api) => void (api = value) },
      ipcRenderer: { on: () => undefined, send: () => undefined, invoke: (...a: unknown[]) => void invoked.push(a) },
    }
    const nodeRequire = createRequire(import.meta.url)
    const Module = nodeRequire('node:module')
    const load = Module._load
    const target = nodeRequire.resolve('../electron/preload.cjs')
    delete nodeRequire.cache[target]
    Module._load = (request: string, ...rest: unknown[]) => (request === 'electron' ? fake : load.call(Module, request, ...rest))
    try {
      nodeRequire(target)
    } finally {
      Module._load = load
      delete nodeRequire.cache[target]
    }
    const names = Object.keys(api).filter((k) => /agent|engine/i.test(k)).sort()
    // The two engine-state methods (F2.5 requirement 10) take nothing to main and bring one word back.
    expect(names).toEqual(['agentSettings', 'chooseAgentBinary', 'clearAgentBinary', 'connectFoundAgent', 'engineState', 'onEngineState', 'restartEngine', 'setAgentExtraNames', 'setAgentModel'])
    api.engineState!('/secret/path')
    api.agentSettings!('/secret/path')
    api.chooseAgentBinary!('claude', '/secret/path')
    api.clearAgentBinary!('claude', '/secret/path')
    api.connectFoundAgent!('claude', '/secret/path')
    api.restartEngine!('/secret/path')
    api.setAgentModel!('opencode', 'a/b', '/secret/path')
    api.setAgentExtraNames!('codex', ['HOME'], '/secret/path')
    expect(invoked).toEqual([
      ['ap:engineState'],
      ['ap:agentSettings'],
      ['ap:chooseAgentBinary', 'claude'],
      ['ap:clearAgentBinary', 'claude'],
      ['ap:connectFoundAgent', 'claude'],
      ['ap:restartEngine'],
      ['ap:setAgentModel', 'opencode', 'a/b'],
      ['ap:setAgentExtraNames', 'codex', ['HOME']],
    ])
  })

  it('[F2.14-AC1] main registers the agent handlers with ids only and spawns serve with an explicit environment', () => {
    const main = readFileSync(join(__dirname, '..', 'electron', 'main.cjs'), 'utf8')
    expect(main).toContain("ipcMain.handle('ap:agentSettings', () =>")
    expect(main).toContain("ipcMain.handle('ap:chooseAgentBinary', async (_e, id) =>")
    expect(main).toContain("ipcMain.handle('ap:clearAgentBinary', (_e, id) =>")
    expect(main).toContain("ipcMain.handle('ap:connectFoundAgent', async (_e, id) =>")
    expect(main).toContain("ipcMain.handle('ap:setAgentModel', (_e, id, model) =>")
    expect(main).toContain("ipcMain.handle('ap:setAgentExtraNames', (_e, id, names) =>")
    expect(main).toContain("ipcMain.handle('ap:restartEngine', async () =>")
    expect(main).toContain('env: plan.env')
    expect(main).not.toContain('codexBinFlags(process.env)')
    // A renderer run start passes the restart gate, so a restart cannot cancel it.
    expect(main).toContain("if (method === 'POST' && requestPath === '/runs') return restartGate.startRun(")
  })
})
