// A graph grant dies with its engine; main registers the files it holds again (#505). The files are
// real, the engine is a fake that answers POST /graphs/grants as the Go API does.
import { existsSync, lstatSync, mkdirSync, mkdtempSync, renameSync, rmSync, symlinkSync, unlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createGraphHandlers, REGISTER_TIMEOUT_MS, type GraphDeps } from '../electron/graphs.cjs'

type Answer = Awaited<ReturnType<GraphDeps['request']>>

let dir: string
beforeEach(() => void (dir = mkdtempSync(join(tmpdir(), 'ap505-'))))
afterEach(() => {
  vi.useRealTimers()
  rmSync(dir, { recursive: true, force: true })
})

function deferred() {
  let resolve!: () => void
  const promise = new Promise<void>((r) => (resolve = r))
  return { promise, resolve }
}
/** Waits for real file system calls without moving the fake clock, as vi.waitFor would. */
const until = async (done: () => boolean) => {
  while (!done()) await new Promise((r) => setImmediate(r))
}
const settle = async () => {
  for (let turn = 0; turn < 20; turn++) await new Promise((r) => setImmediate(r))
}

function answerGrant(body: { path: string; mode: string }, id: string): Answer {
  const info = existsSync(body.path) ? lstatSync(body.path) : null
  if (body.mode === 'open' && !info) return { status: 404, body: { error: { code: 'not_found' } } }
  if (body.mode === 'open' && !info!.isFile()) return { status: 422, body: { error: { code: 'not_regular' } } }
  if (body.mode === 'create' && info) return { status: 409, body: { error: { code: 'exists' } } }
  return { status: 201, body: { grant: id, label: 'a.yaml', exists: info !== null } }
}

function setup() {
  const calls: { method: string; path: string; body?: any }[] = []
  const lost: string[][] = []
  let issued = 0
  let next = ''
  const engine = {
    hold: undefined as ((path: string) => Promise<void> | void) | undefined,
    dialog: undefined as (() => void) | undefined,
    restarted: async () => undefined as void,
  }
  const h = createGraphHandlers({
    request: async (method, path, body) => {
      calls.push({ method, path, body })
      if (method === 'DELETE') return { status: 204, body: null }
      await engine.hold?.((body as { path: string }).path)
      return answerGrant(body as { path: string; mode: string }, `engine${++issued}`)
    },
    showOpen: async () => {
      engine.dialog?.()
      return { canceled: false, filePaths: [next] }
    },
    showSave: async () => ({ canceled: false, filePath: next }),
    recents: { list: () => [], pathOf: () => undefined, add: () => undefined, remove: () => undefined },
    onLost: (handles) => lost.push(handles),
    restarted: () => engine.restarted(),
  })
  const choose = (file: string) => {
    next = file
    return h.openGraph()
  }
  const open = async (file: string, create = false) => {
    next = file
    const r = await (create ? h.newGraph() : h.openGraph())
    if (!('grant' in r)) throw new Error('not granted')
    return r.grant
  }
  const restart = async () => {
    h.forgetGrants()
    calls.length = 0
    await h.registerAll()
  }
  const engineGrant = (handle: string) => (h.translate({ grant: handle }) as { grant: string }).grant
  return { h, calls, lost, engine, choose, open, restart, engineGrant }
}

const graph = (name: string) => {
  const file = join(dir, name)
  writeFileSync(file, 'x')
  return file
}
const granted = (calls: { method: string; body?: any }[]) => calls.filter((c) => c.method === 'POST').map((c) => [c.body.path, c.body.mode])
const revoked = (calls: { method: string; path: string }[]) => calls.filter((c) => c.method === 'DELETE').map((c) => c.path.split('/').pop())

describe('graph grants after an engine restart', () => {
  it('registers the held file again; the handle names the new grant', async () => {
    const s = setup()
    const file = graph('a.yaml')
    const handle = await s.open(file)
    await s.restart()
    expect(granted(s.calls)).toEqual([[file, 'open']])
    expect(s.engineGrant(handle)).toBe('engine2')
    expect(s.lost).toEqual([])
  })

  it('a new graph is granted for creation until it is saved, then as an existing file', async () => {
    const s = setup()
    const file = join(dir, 'new.yaml')
    const handle = await s.open(file, true)
    await s.restart()
    expect(granted(s.calls)).toEqual([[file, 'open'], [file, 'create']])
    expect(s.engineGrant(handle)).toBe('engine3')
    writeFileSync(file, 'saved')
    await s.restart()
    expect(granted(s.calls)).toEqual([[file, 'open']])
    expect(s.engineGrant(handle)).not.toBe(handle)
    expect(s.lost).toEqual([])
  })

  it('a deleted file comes back for creation, so a save asks about it', async () => {
    const s = setup()
    const file = graph('a.yaml')
    const handle = await s.open(file)
    unlinkSync(file)
    await s.restart()
    expect(granted(s.calls)).toEqual([[file, 'open'], [file, 'create']])
    expect(s.engineGrant(handle)).not.toBe(handle)
  })

  it('never revives a closed handle, closed while the engine was stopped', async () => {
    const s = setup()
    const handle = await s.open(graph('a.yaml'))
    s.h.forgetGrants()
    s.calls.length = 0
    expect(await s.h.closeGraph(handle)).toBe(true)
    await s.h.registerAll()
    expect(s.calls).toEqual([])
    expect(s.engineGrant(handle)).toBe(handle)
  })

  it('never revives a handle closed while its file was being registered', async () => {
    const s = setup()
    const handle = await s.open(graph('a.yaml'))
    s.engine.hold = async () => void (await s.h.closeGraph(handle))
    await s.restart()
    expect(s.calls.at(-1)).toMatchObject({ method: 'DELETE', path: '/graphs/grants/engine2' })
    expect(s.engineGrant(handle)).toBe(handle)
    expect(s.lost).toEqual([])
  })

  it('leaves a refused file dead for good and restores the others', async () => {
    const s = setup()
    const bad = graph('bad.yaml')
    const lost = await s.open(bad)
    const kept = await s.open(graph('kept.yaml'))
    unlinkSync(bad)
    mkdirSync(bad)
    await s.restart()
    expect(s.lost).toEqual([[lost]])
    expect(s.engineGrant(lost)).toBe(lost)
    expect(s.engineGrant(kept)).not.toBe(kept)
    rmSync(bad, { recursive: true })
    writeFileSync(bad, 'x')
    await s.restart()
    expect(granted(s.calls)).toEqual([[join(dir, 'kept.yaml'), 'open']])
  })

  it.skipIf(process.platform === 'win32')('refuses a path that now leads to another file', async () => {
    const s = setup()
    for (const name of ['one', 'two']) {
      mkdirSync(join(dir, name))
      writeFileSync(join(dir, name, 'a.yaml'), name)
    }
    symlinkSync(join(dir, 'one'), join(dir, 'link'))
    const handle = await s.open(join(dir, 'link', 'a.yaml'))
    unlinkSync(join(dir, 'link'))
    symlinkSync(join(dir, 'two'), join(dir, 'link'))
    await s.restart()
    expect(s.calls).toEqual([])
    expect(s.lost).toEqual([[handle]])
  })

  it.skipIf(process.platform === 'win32')('refuses a directory replaced by a link to elsewhere', async () => {
    const s = setup()
    mkdirSync(join(dir, 'real'))
    writeFileSync(join(dir, 'real', 'a.yaml'), 'x')
    const handle = await s.open(join(dir, 'real', 'a.yaml'))
    renameSync(join(dir, 'real'), join(dir, 'moved'))
    symlinkSync(join(dir, 'moved'), join(dir, 'real'))
    await s.restart()
    expect(s.lost).toEqual([[handle]])
  })

  it('a registration that got no answer is tried again at the next start', async () => {
    const s = setup()
    const handle = await s.open(graph('a.yaml'))
    s.engine.hold = () => Promise.reject(new Error('down'))
    await s.restart()
    expect(s.lost).toEqual([])
    s.engine.hold = undefined
    await s.restart()
    expect(s.engineGrant(handle)).not.toBe(handle)
  })

  it('asks again when the engine went away before the grant was stored', async () => {
    const s = setup()
    const file = graph('a.yaml')
    s.engine.hold = () => {
      s.engine.hold = undefined
      s.h.forgetGrants()
    }
    const handle = await s.open(file)
    expect(s.engineGrant(handle)).toBe('engine2')
    expect(s.calls.map((c) => c.method)).toEqual(['POST', 'DELETE', 'POST'])
  })

  it('tries again at the next start when the engine went away while restoring', async () => {
    const s = setup()
    const handle = await s.open(graph('a.yaml'))
    s.engine.hold = () => s.h.forgetGrants()
    await s.restart()
    expect(s.engineGrant(handle)).toBe(handle)
    expect(s.lost).toEqual([])
    s.engine.hold = undefined
    await s.restart()
    expect(s.engineGrant(handle)).not.toBe(handle)
  })

  it('forgets every handle when the page is replaced', async () => {
    const s = setup()
    await s.open(graph('a.yaml'))
    await s.h.closeAll()
    expect(s.calls.at(-1)).toMatchObject({ method: 'DELETE' })
    await s.restart()
    expect(s.calls).toEqual([])
  })

  it('waits for the restart before asking the new engine', async () => {
    const s = setup()
    const over = deferred()
    s.engine.restarted = () => over.promise
    s.engine.hold = () => {
      s.engine.hold = undefined
      s.h.forgetGrants()
    }
    const opening = s.choose(graph('a.yaml'))
    await until(() => s.calls.length === 1)
    await settle()
    expect(s.calls).toHaveLength(1)
    over.resolve()
    expect(await opening).toMatchObject({ ok: true })
  })

  it.skipIf(process.platform === 'win32')('gives back a grant made while the path was led elsewhere', async () => {
    const s = setup()
    for (const name of ['one', 'two']) {
      mkdirSync(join(dir, name))
      writeFileSync(join(dir, name, 'a.yaml'), name)
    }
    symlinkSync(join(dir, 'one'), join(dir, 'link'))
    const handle = await s.open(join(dir, 'link', 'a.yaml'))
    s.engine.hold = () => {
      unlinkSync(join(dir, 'link'))
      symlinkSync(join(dir, 'two'), join(dir, 'link'))
    }
    await s.restart()
    expect(revoked(s.calls)).toEqual(['engine2'])
    expect(s.lost).toEqual([[handle]])
    expect(s.engineGrant(handle)).toBe(handle)
  })

  it.each(['the dialog was open', 'the engine was asked'])('keeps nothing for a page replaced while %s', async (when) => {
    const s = setup()
    const replace = () => void s.h.closeAll()
    if (when === 'the dialog was open') s.engine.dialog = replace
    else s.engine.hold = replace
    expect(await s.choose(graph('a.yaml'))).toEqual({ canceled: true })
    expect(revoked(s.calls)).toEqual(['engine1'])
    s.engine.hold = undefined
    await s.restart()
    expect(s.calls).toEqual([])
  })

  it('keeps nothing for a page replaced while its file was being registered again', async () => {
    const s = setup()
    await s.open(graph('a.yaml'))
    s.engine.hold = () => void s.h.closeAll()
    await s.restart()
    expect(revoked(s.calls)).toEqual(['engine2'])
    expect(s.lost).toEqual([])
    s.engine.hold = undefined
    await s.restart()
    expect(s.calls).toEqual([])
  })
})

describe('a registration that does not answer', () => {
  const hanging = async (names: string[]) => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const s = setup()
    const handles: string[] = []
    for (const name of names) handles.push(await s.open(graph(name)))
    const kept = await s.open(graph('kept.yaml'))
    const answer = deferred()
    s.engine.hold = (path) => (path.endsWith('kept.yaml') ? undefined : answer.promise)
    let over = false
    const restart = s.restart().then(() => void (over = true))
    await until(() => granted(s.calls).length === names.length + 1 && s.engineGrant(kept) !== kept)
    return { s, handles, kept, answer, restart, isOver: () => over }
  }

  it('is given up once for all files after the limit; the others are restored', async () => {
    const { s, handles, kept, restart, isOver } = await hanging(['a.yaml', 'b.yaml', 'c.yaml'])
    await vi.advanceTimersByTimeAsync(REGISTER_TIMEOUT_MS - 1)
    await settle()
    expect(isOver()).toBe(false)
    await vi.advanceTimersByTimeAsync(1)
    await restart
    expect(s.lost).toEqual([handles])
    expect(s.engineGrant(kept)).not.toBe(kept)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('gives back a grant that arrives after the limit and keeps the file cut off', async () => {
    const { s, handles, answer, restart } = await hanging(['a.yaml'])
    await vi.advanceTimersByTimeAsync(REGISTER_TIMEOUT_MS)
    await restart
    answer.resolve()
    await until(() => revoked(s.calls).length > 0)
    expect(revoked(s.calls)).toEqual(['engine4'])
    expect(s.engineGrant(handles[0]!)).toBe(handles[0])
    s.engine.hold = undefined
    await s.restart()
    expect(granted(s.calls)).toEqual([[join(dir, 'kept.yaml'), 'open']])
  })

  it('changes nothing when it answers after a newer restart', async () => {
    const { s, handles, answer, restart } = await hanging(['a.yaml'])
    s.h.forgetGrants() // that engine went away too: the file is not lost
    await vi.advanceTimersByTimeAsync(REGISTER_TIMEOUT_MS)
    await restart
    expect(s.lost).toEqual([])
    s.engine.hold = undefined
    await s.restart()
    const current = s.engineGrant(handles[0]!)
    expect(current).not.toBe(handles[0])
    answer.resolve()
    await until(() => revoked(s.calls).length > 0)
    expect(s.engineGrant(handles[0]!)).toBe(current)
    expect(revoked(s.calls)).not.toContain(current)
  })
})
