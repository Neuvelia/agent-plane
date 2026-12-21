import * as realFs from 'node:fs'
import { existsSync, mkdtempSync, readFileSync, readdirSync, statSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { MAX, createRepositories, type RepositoryDeps } from '../electron/repositories.cjs'

type Call = { method: string; path: string; body?: any }
type Answer = { status: number; body: any }

// A fake engine: roots maps a chosen folder to its canonical root (a symlink resolves to the same root).
function engine(roots: Record<string, string> = {}, refuse: Record<string, string> = {}) {
  const calls: Call[] = []
  const grants = new Map<string, string>() // root -> grant
  const state = { down: false, forced: {} as Record<string, number> }
  const request = async (method: string, path: string, body?: any): Promise<Answer> => {
    calls.push({ method, path, body })
    if (state.down) throw new Error('the agentplane sidecar is not running')
    if (method === 'POST' && path === '/repositories/grants') {
      const forcedStatus = state.forced[body.path]
      if (forcedStatus) return { status: forcedStatus, body: { error: { code: forcedStatus === 503 ? 'repositories_unavailable' : 'bad_request' } } }
      const code = refuse[body.path]
      if (code === 'too_many') return { status: 409, body: { error: { code } } }
      if (code) return { status: 422, body: { error: { code, message: code } } }
      const root = roots[body.path] ?? body.path
      if (!grants.has(root)) grants.set(root, `grant${grants.size + 1}`)
      return { status: 200, body: { grant: grants.get(root), status: 'ready', root, label: root.split('/').pop() } }
    }
    if (method === 'DELETE' && path.startsWith('/repositories/grants/')) {
      const grant = decodeURIComponent(path.slice('/repositories/grants/'.length))
      const root = [...grants].find(([, g]) => g === grant)?.[0]
      if (!root) return { status: 404, body: { error: { code: 'not_found' } } }
      grants.delete(root)
      return { status: 204, body: null }
    }
    return { status: 500, body: null }
  }
  return { request, calls, grants, state }
}

function setup(opts: { picks?: (string | null)[]; roots?: Record<string, string>; refuse?: Record<string, string>; fs?: any; file?: string; idBase?: number } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'ap-repos-'))
  const file = opts.file ?? join(dir, 'sub', 'repositories.json')
  const eng = engine(opts.roots, opts.refuse)
  const picks = [...(opts.picks ?? [])]
  let n = opts.idBase ?? 0
  const picked: string[] = []
  const deps: RepositoryDeps = {
    request: eng.request,
    pickFolder: async () => {
      const next = picks.shift()
      if (next) picked.push(next)
      return next ? { canceled: false, filePaths: [next] } : { canceled: true, filePaths: [] }
    },
    randomId: () => `id${++n}`,
    now: () => Date.UTC(2026, 11, 3, 10, 0, 0),
    ...(opts.fs ? { fs: opts.fs } : {}),
  }
  const make = () => createRepositories(file, deps)
  return { repos: make(), make, file, dir, eng, deps }
}

const stored = (file: string) => JSON.parse(readFileSync(file, 'utf8'))

describe('repository list: add (main process)', () => {
  it('[F2.13-AC1] adds one ready entry from the folder dialog, with id, label, status and the root as display text', async () => {
    const { repos, eng, file } = setup({ picks: ['/work/app'] })
    expect(await repos.add()).toEqual({ ok: true, entry: { id: 'id1', label: 'app', status: 'ready', path: '/work/app' } })
    expect(repos.list()).toEqual({ items: [{ id: 'id1', label: 'app', status: 'ready', path: '/work/app' }], notice: null })
    expect(eng.calls).toEqual([{ method: 'POST', path: '/repositories/grants', body: { path: '/work/app' } }])
    expect(stored(file)).toEqual({ version: 1, items: [{ id: 'id1', path: '/work/app', label: 'app', addedAt: '2026-12-03T10:00:00.000Z' }] })
  })

  it('[F2.13-AC1] a cancelled dialog changes nothing and leaves the file untouched', async () => {
    const { repos, eng, file } = setup({ picks: [] })
    expect(await repos.add()).toEqual({ ok: false, reason: 'cancelled' })
    expect(repos.list().items).toEqual([])
    expect(eng.calls).toEqual([])
    expect(existsSync(file)).toBe(false)
  })

  it('[F2.13-AC1] has no way to take a path: an unknown id, even a path-like one, is just not found', async () => {
    const { repos, eng } = setup({ picks: ['/work/app'] })
    await repos.add()
    const before = eng.calls.length
    expect(await repos.remove('/work/app')).toEqual({ ok: false, reason: 'not_found' })
    expect(await repos.remove('../../etc')).toEqual({ ok: false, reason: 'not_found' })
    expect(eng.calls).toHaveLength(before)
    expect(repos.list().items).toHaveLength(1)
    expect(repos.rootOf('/work/app')).toBeUndefined()
  })

  it('[F2.13-AC1] the preload exposes exactly the four id-based repository methods, none with a path', () => {
    const invoked: unknown[][] = []
    type Fn = (...a: unknown[]) => unknown
    let api = {} as Record<string, Fn> & Record<'repositories' | 'addRepository' | 'removeRepository' | 'recheckRepositories', Fn>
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
    const names = Object.keys(api).filter((k) => /repositor/i.test(k)).sort()
    expect(names).toEqual(['addRepository', 'recheckRepositories', 'removeRepository', 'repositories'])
    expect(api.repositories.length).toBe(0)
    expect(api.addRepository.length).toBe(0)
    expect(api.recheckRepositories.length).toBe(0)
    expect(api.removeRepository.length).toBe(1)
    api.addRepository('/secret/path')
    api.repositories('/secret/path')
    api.recheckRepositories('/secret/path')
    expect(invoked).toEqual([['ap:addRepository'], ['ap:repositories'], ['ap:recheckRepositories']])
    api.removeRepository('id1')
    expect(invoked[3]).toEqual(['ap:removeRepository', 'id1'])
  })

  it('[F2.13-AC1] main registers no IPC handler that takes a path', () => {
    const main = readFileSync(join(__dirname, '..', 'electron', 'main.cjs'), 'utf8')
    expect(main).toContain("ipcMain.handle('ap:addRepository', () =>")
    expect(main).toContain("ipcMain.handle('ap:repositories', () =>")
    expect(main).toContain("ipcMain.handle('ap:recheckRepositories', () =>")
    expect(main).toContain("ipcMain.handle('ap:removeRepository', (_e, id) =>")
  })

  it('[F2.13-AC2] [F2.13-AC1] a refused folder is reported with the engine code and adds nothing', async () => {
    const { repos, file } = setup({ picks: ['/p/a', '/p/b', '/p/c', '/p/d', '/p/e', '/p/f', '/p/g'], refuse: { '/p/a': 'missing', '/p/b': 'not_accessible', '/p/c': 'not_git_repository', '/p/d': 'not_repository_root', '/p/e': 'no_commit', '/p/f': 'git_unavailable', '/p/g': 'too_many' } })
    const reasons: unknown[] = []
    for (let i = 0; i < 7; i++) reasons.push((await repos.add()) as unknown)
    // The fake engine's message is the code; every typed refusal passes it on as received (F2.13 requirement 3).
    const detail = (reason: string) => (reason === 'too_many' ? {} : { message: reason })
    expect(reasons).toEqual(['missing', 'not_accessible', 'not_git_repository', 'not_repository_root', 'no_commit', 'git_unavailable', 'too_many'].map((reason) => ({ ok: false, reason, ...detail(reason) })))
    expect(repos.list().items).toEqual([])
    expect(existsSync(file)).toBe(false)
  })

  // A not_repository_root answer as the engine sends it, with a chosen root label and message.
  function notRootEngine(rootLabel: unknown, message: unknown) {
    const calls: Call[] = []
    const request = async (method: string, path: string, body?: any): Promise<Answer> => {
      calls.push({ method, path, body })
      return { status: 422, body: { error: { code: 'not_repository_root', message }, root_label: rootLabel } }
    }
    return { request, calls }
  }
  const notRootSetup = (rootLabel: unknown, message: unknown) => {
    const eng = notRootEngine(rootLabel, message)
    const file = join(mkdtempSync(join(tmpdir(), 'ap-repos-')), 'repositories.json')
    const repos = createRepositories(file, { request: eng.request, pickFolder: async () => ({ canceled: false, filePaths: ['/home/u/project/src'] }) })
    return { repos, file }
  }
  const ENGINE_MESSAGE = 'the folder is not the root of its Git working tree'

  it('[F2.13-AC2] a subfolder refusal passes the root folder name and the engine message as received', async () => {
    const { repos, file } = notRootSetup('project', ENGINE_MESSAGE)
    expect(await repos.add()).toEqual({ ok: false, reason: 'not_repository_root', rootLabel: 'project', message: ENGINE_MESSAGE })
    expect(repos.list().items).toEqual([])
    expect(existsSync(file)).toBe(false)
  })

  it('[F2.13-AC10] a root name or message that could name a path is dropped, never passed on', async () => {
    for (const [rootLabel, message] of [
      ['/home/u/project', 'the root is /home/u/project'],
      ['u/project', 'C:\\Users\\u'],
      ['..', 'nul\0byte'],
      ['x'.repeat(513), 'y'.repeat(513)],
      [42, { text: 'no' }],
    ]) {
      const { repos } = notRootSetup(rootLabel, message)
      expect(await repos.add()).toEqual({ ok: false, reason: 'not_repository_root' })
    }
  })

  it('[F2.13-AC5] a listed entry that is no longer the root shows the root folder name after Check again', async () => {
    const roots: Record<string, string> = {}
    const { repos, eng, deps, file } = setup({ picks: ['/w/a'], roots })
    await repos.add()
    const answer = eng.request
    const later = createRepositories(file, {
      ...deps,
      request: async (method, path, body) =>
        method === 'POST' ? { status: 422, body: { error: { code: 'not_repository_root', message: ENGINE_MESSAGE }, root_label: 'w' } } : answer(method, path, body),
    })
    const checked = await later.recheck()
    expect(checked.items).toEqual([{ id: 'id1', label: 'a', status: 'not_repository_root', path: '/w/a', rootLabel: 'w', message: ENGINE_MESSAGE }])
  })

  it('[F2.13-AC10] an engine that cannot be asked adds nothing and reports unknown', async () => {
    const { repos, eng, file } = setup({ picks: ['/work/app'] })
    eng.state.down = true
    expect(await repos.add()).toEqual({ ok: false, reason: 'unknown' })
    expect(repos.list().items).toEqual([])
    expect(existsSync(file)).toBe(false)
  })

  it('[F2.13-AC8] the same root twice keeps one entry and the same id', async () => {
    const { repos, file } = setup({ picks: ['/work/app', '/work/app'] })
    const first = await repos.add()
    const second = await repos.add()
    expect(first).toEqual(second)
    expect(repos.list().items).toHaveLength(1)
    expect(stored(file).items).toHaveLength(1)
  })

  it('[F2.13-AC8] a symlink path resolves to the canonical root and keeps one entry', async () => {
    const { repos } = setup({ picks: ['/work/app', '/links/app-link'], roots: { '/links/app-link': '/work/app' } })
    await repos.add()
    const again = await repos.add()
    expect(again).toMatchObject({ ok: true, entry: { id: 'id1', path: '/work/app' } })
    expect(repos.list().items).toEqual([{ id: 'id1', label: 'app', status: 'ready', path: '/work/app' }])
  })

  it('[F2.13-AC8] the 51st distinct root is refused with too_many, nothing is written and its grant is given back', async () => {
    const picks = Array.from({ length: MAX + 1 }, (_, i) => `/r/repo${i}`)
    const { repos, eng, file } = setup({ picks })
    for (let i = 0; i < MAX; i++) expect(await repos.add()).toMatchObject({ ok: true })
    const before = readFileSync(file, 'utf8')
    expect(await repos.add()).toEqual({ ok: false, reason: 'too_many' })
    expect(repos.list().items).toHaveLength(MAX)
    expect(readFileSync(file, 'utf8')).toBe(before)
    expect(eng.grants.has('/r/repo50')).toBe(false)
  })
})

describe('repository list: persistence (main process)', () => {
  it('[F2.13-AC3] a new instance on the same file lists the same ids, labels and order', async () => {
    const { repos, make, file } = setup({ picks: ['/w/b', '/w/a', '/w/c'] })
    await repos.add()
    await repos.add()
    await repos.add()
    expect(stored(file)).toEqual({
      version: 1,
      items: [
        { id: 'id1', path: '/w/b', label: 'b', addedAt: '2026-12-03T10:00:00.000Z' },
        { id: 'id2', path: '/w/a', label: 'a', addedAt: '2026-12-03T10:00:00.000Z' },
        { id: 'id3', path: '/w/c', label: 'c', addedAt: '2026-12-03T10:00:00.000Z' },
      ],
    })
    // Status is runtime only: a fresh instance has asked no engine yet.
    expect(make().list()).toEqual({
      items: [
        { id: 'id1', label: 'b', status: 'unknown', path: '/w/b' },
        { id: 'id2', label: 'a', status: 'unknown', path: '/w/a' },
        { id: 'id3', label: 'c', status: 'unknown', path: '/w/c' },
      ],
      notice: null,
    })
  })

  it.skipIf(process.platform === 'win32')('[F2.13-AC3] the file is mode 0600', async () => {
    const { repos, file } = setup({ picks: ['/w/a'] })
    await repos.add()
    expect(statSync(file).mode & 0o777).toBe(0o600)
  })

  it('[F2.13-AC3] writes through a temp file and leaves none behind', async () => {
    const { repos, file } = setup({ picks: ['/w/a'] })
    await repos.add()
    expect(readdirSync(join(file, '..'))).toEqual(['repositories.json'])
  })

  it('[F2.13-AC3] a failed write keeps the previous list, reports not_saved and gives the grant back', async () => {
    let failRename = false
    const fs = { ...realFs, renameSync: (a: string, b: string) => (failRename ? (() => { throw new Error('EXDEV') })() : realFs.renameSync(a, b)) }
    const { repos, file, eng } = setup({ picks: ['/w/a', '/w/b'], fs })
    await repos.add()
    const before = readFileSync(file, 'utf8')
    failRename = true
    expect(await repos.add()).toEqual({ ok: false, reason: 'not_saved' })
    expect(repos.list().items.map((i) => i.label)).toEqual(['a'])
    expect(readFileSync(file, 'utf8')).toBe(before)
    expect(readdirSync(join(file, '..'))).toEqual(['repositories.json'])
    expect(eng.grants.has('/w/b')).toBe(false)
  })

  it('[F2.13-AC3] a corrupt file loads as an empty list with one notice, until the next successful write', async () => {
    const { make, file } = setup()
    realFs.mkdirSync(join(file, '..'), { recursive: true })
    writeFileSync(file, '{not json')
    const fresh = make()
    expect(fresh.list()).toEqual({ items: [], notice: 'reset' })
    expect(readFileSync(file, 'utf8')).toBe('{not json') // reading never rewrites
  })

  it('[F2.13-AC3] a version 2 file loads as empty with a notice, and an add clears the notice', async () => {
    const { make, file, eng } = setup({ picks: ['/w/a'] })
    realFs.mkdirSync(join(file, '..'), { recursive: true })
    writeFileSync(file, JSON.stringify({ version: 2, items: [{ id: 'x', path: '/x', label: 'x' }] }))
    const fresh = make()
    expect(fresh.list()).toEqual({ items: [], notice: 'reset' })
    expect(eng.calls).toEqual([])
    const { repos: other } = setup({ picks: ['/w/a'], file })
    expect(await other.add()).toMatchObject({ ok: true })
    expect(other.list().notice).toBeNull()
    expect(stored(file).version).toBe(1)
  })

  it('[F2.13-AC3] a missing file is an empty list without a notice', () => {
    const { repos } = setup()
    expect(repos.list()).toEqual({ items: [], notice: null })
  })

  it('[F2.13-AC3] registerAll starts every entry as unknown, registers in file order and grants only ready answers', async () => {
    const { repos, file } = setup({ picks: ['/w/a', '/w/b', '/w/c'] })
    await repos.add()
    await repos.add()
    await repos.add()
    const fresh = setup({ file, refuse: { '/w/b': 'missing' } })
    fresh.eng.calls.length = 0
    const pending = fresh.repos.registerAll()
    expect(fresh.repos.list().items.map((i) => i.status)).toEqual(['unknown', 'unknown', 'unknown'])
    const done = await pending
    expect(fresh.eng.calls.map((c) => c.body.path)).toEqual(['/w/a', '/w/b', '/w/c'])
    expect(done.items.map((i) => i.status)).toEqual(['ready', 'missing', 'ready'])
    expect(fresh.repos.rootOf('id1')).toBe('/w/a')
    expect(fresh.repos.rootOf('id2')).toBeUndefined()
    expect([...fresh.eng.grants.keys()]).toEqual(['/w/a', '/w/c'])
  })

  it('[F2.13-AC3] addedAt is kept by a later write, and a stored relative path never reaches the engine', async () => {
    const { repos, file, eng } = setup({ picks: ['/w/a', '/w/b'] })
    await repos.add()
    realFs.writeFileSync(file, JSON.stringify({ version: 1, items: [{ id: 'id1', path: '/w/a', label: 'a', addedAt: 'old' }, { id: 'x', path: 'relative/dir', label: 'r' }] }))
    const fresh = setup({ file, picks: ['/w/b'], idBase: 10 })
    expect(fresh.repos.list().items.map((i) => i.id)).toEqual(['id1'])
    await fresh.repos.add()
    expect(stored(file).items).toEqual([
      { id: 'id1', path: '/w/a', label: 'a', addedAt: 'old' },
      { id: 'id11', path: '/w/b', label: 'b', addedAt: '2026-12-03T10:00:00.000Z' },
    ])
    expect(eng.calls.length).toBeGreaterThan(0)
  })

  it('[F2.13-AC3] one entry the engine answers 400 for does not stop the later entries at start-up', async () => {
    const { repos, file } = setup({ picks: ['/w/a', '/w/bad', '/w/c'] })
    await repos.add()
    await repos.add()
    await repos.add()
    const fresh = setup({ file })
    fresh.eng.state.forced['/w/bad'] = 400
    const done = await fresh.repos.registerAll()
    expect(done.items.map((i) => i.status)).toEqual(['ready', 'unknown', 'ready'])
    expect(fresh.eng.calls.filter((c) => c.method === 'POST')).toHaveLength(3)
  })

  it('[F2.13-AC10] forgetGrants (sidecar exited) turns every entry unknown and drops the roots', async () => {
    const { repos } = setup({ picks: ['/w/a'] })
    await repos.add()
    expect(repos.rootOf('id1')).toBe('/w/a')
    repos.forgetGrants()
    expect(repos.list().items.map((i) => i.status)).toEqual(['unknown'])
    expect(repos.rootOf('id1')).toBeUndefined()
  })

  it('[F2.13-AC10] a 400 or 503 answer on add is reported as unknown and adds nothing', async () => {
    const { repos, eng } = setup({ picks: ['/w/a', '/w/b'] })
    eng.state.forced['/w/a'] = 400
    eng.state.forced['/w/b'] = 503
    expect(await repos.add()).toEqual({ ok: false, reason: 'unknown' })
    expect(await repos.add()).toEqual({ ok: false, reason: 'unknown' })
    expect(repos.list().items).toEqual([])
  })

  it('[F2.13-AC5] re-adding a listed folder that is no longer accessible refuses it and the entry stops being ready', async () => {
    const refuse: Record<string, string> = {}
    const { repos } = setup({ picks: ['/w/a', '/w/a'], refuse })
    await repos.add()
    refuse['/w/a'] = 'not_accessible'
    expect(await repos.add()).toEqual({ ok: false, reason: 'not_accessible', message: 'not_accessible' })
    expect(repos.list().items).toEqual([{ id: 'id1', label: 'a', status: 'not_accessible', path: '/w/a', message: 'not_accessible' }])
    expect(repos.rootOf('id1')).toBeUndefined()
  })
})

describe('repository list: remove and re-check (main process)', () => {
  it('[F2.13-AC4] remove revokes the held grant, deletes the entry and its file line, and a second remove is not_found', async () => {
    const { repos, eng, file } = setup({ picks: ['/w/a', '/w/b'] })
    await repos.add()
    await repos.add()
    expect(await repos.remove('id1')).toEqual({ ok: true })
    expect(eng.calls.at(-1)).toEqual({ method: 'DELETE', path: '/repositories/grants/grant1', body: undefined })
    expect(repos.list().items.map((i) => i.id)).toEqual(['id2'])
    expect(stored(file).items.map((i: { id: string }) => i.id)).toEqual(['id2'])
    expect(await repos.remove('id1')).toEqual({ ok: false, reason: 'not_found' })
  })

  it('[F2.13-AC4] remove still ends with the entry gone when the engine says 404 or is down', async () => {
    const { repos, eng, file } = setup({ picks: ['/w/a', '/w/b'] })
    await repos.add()
    await repos.add()
    eng.grants.clear() // the engine no longer knows the grant: 404
    expect(await repos.remove('id1')).toEqual({ ok: true })
    eng.state.down = true
    expect(await repos.remove('id2')).toEqual({ ok: true })
    expect(repos.list().items).toEqual([])
    expect(stored(file).items).toEqual([])
  })

  it('[F2.13-AC4] a failed write on remove keeps the entry', async () => {
    let failRename = false
    const fs = { ...realFs, renameSync: (a: string, b: string) => (failRename ? (() => { throw new Error('EXDEV') })() : realFs.renameSync(a, b)) }
    const { repos } = setup({ picks: ['/w/a'], fs })
    await repos.add()
    failRename = true
    expect(await repos.remove('id1')).toEqual({ ok: false, reason: 'not_saved' })
    expect(repos.list().items).toHaveLength(1)
  })

  it('[F2.13-AC5] recheck keeps an entry listed with the engine code, and a later ready answer restores it', async () => {
    const refuse: Record<string, string> = {}
    const { repos, eng } = setup({ picks: ['/w/a', '/w/b'], refuse })
    await repos.add()
    await repos.add()
    refuse['/w/a'] = 'missing'
    refuse['/w/b'] = 'not_accessible'
    const checked = await repos.recheck()
    expect(checked.items.map((i) => [i.id, i.status])).toEqual([['id1', 'missing'], ['id2', 'not_accessible']])
    expect(repos.rootOf('id1')).toBeUndefined()
    delete refuse['/w/a']
    expect((await repos.recheck()).items.map((i) => i.status)).toEqual(['ready', 'not_accessible'])
    expect(eng.calls.filter((c) => c.method === 'POST').map((c) => c.body.path)).toEqual(['/w/a', '/w/b', '/w/a', '/w/b', '/w/a', '/w/b'])
  })

  it('[F2.13-AC5] a stored root that now resolves to another repository stops being ready', async () => {
    const roots: Record<string, string> = {}
    const { repos } = setup({ picks: ['/w/a'], roots })
    await repos.add()
    roots['/w/a'] = '/w/other'
    const checked = await repos.recheck()
    expect(checked.items).toEqual([{ id: 'id1', label: 'a', status: 'not_repository_root', path: '/w/a' }])
    expect(repos.rootOf('id1')).toBeUndefined()
    expect((await repos.registerAll()).items.map((i) => i.status)).toEqual(['not_repository_root'])
    delete roots['/w/a']
    expect((await repos.recheck()).items.map((i) => i.status)).toEqual(['ready'])
  })

  it('[F2.13-AC10] with the sidecar unreachable every entry is unknown, never ready', async () => {
    const { repos, eng } = setup({ picks: ['/w/a', '/w/b'] })
    await repos.add()
    await repos.add()
    eng.state.down = true
    const after = await repos.registerAll()
    expect(after.items.map((i) => i.status)).toEqual(['unknown', 'unknown'])
    expect((await repos.recheck()).items.map((i) => i.status)).toEqual(['unknown', 'unknown'])
    expect(repos.rootOf('id1')).toBeUndefined()
  })

  it('[F2.13-AC10] a path with a marker appears in what the renderer receives only as the display path', async () => {
    const marker = 'MARKER-7f3a'
    const folder = `/home/${marker}/app`
    const { repos } = setup({ picks: [folder] })
    const added = await repos.add()
    const list = repos.list()
    const rechecked = await repos.recheck()
    const removed = await repos.remove('nope')
    // Everything else the bridge returns is free of it; only the `path` field carries it.
    const strip = (v: unknown) => JSON.parse(JSON.stringify(v, (k, x) => (k === 'path' || k === 'label' ? '' : x)))
    for (const answer of [added, list, rechecked, removed]) expect(JSON.stringify(strip(answer))).not.toContain(marker)
    expect(list.items[0]?.path).toBe(folder)
  })

  it('serialises two adds so neither is lost', async () => {
    const { repos, file } = setup({ picks: ['/w/a', '/w/b'] })
    const [x, y] = await Promise.all([repos.add(), repos.add()])
    expect([x, y]).toEqual([expect.objectContaining({ ok: true }), expect.objectContaining({ ok: true })])
    expect(stored(file).items.map((i: { path: string }) => i.path)).toEqual(['/w/a', '/w/b'])
  })
})
