import { mkdir, mkdtemp, readFile, readdir, rm, stat, symlink, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { isAllowed } from '../electron/allowlist.cjs'
import { createRunExporter, type ExportResponse } from '../electron/runExport.cjs'

// F3.7c: the main-process handler behind `ap:exportRun` (ADR-0100). The renderer
// passes a run id and a format; main reads, asks for the file and writes it.

const RUN = '0b6f4d2e-1c3a-4e5f-8a9b-0c1d2e3f4a5b'
const BYTES = new Uint8Array([123, 34, 195, 169, 34, 125, 10]) // {"é"}\n

let dir: string
let storeDir: string
beforeEach(async () => {
  dir = await mkdtemp(join(tmpdir(), 'ap-export-'))
  storeDir = join(dir, 'runs')
  await mkdir(join(storeDir, RUN), { recursive: true })
})
afterEach(async () => {
  await rm(dir, { recursive: true, force: true })
})

interface Options {
  choose?: string | null
  answer?: () => Response
  endpoint?: { base: string; token: string } | null
}

function exporter({ choose = null, answer = () => new Response(BYTES, { status: 200 }), endpoint = { base: 'http://127.0.0.1:4100', token: 'tok' } }: Options = {}) {
  const requests: { url: string; headers: Record<string, string> }[] = []
  const dialogs: { defaultPath: string; filters: { extensions: string[] }[] }[] = []
  const e = createRunExporter({
    endpoint: async () => endpoint,
    fetch: async (url, init) => {
      requests.push({ url, headers: init.headers })
      return answer() as unknown as ExportResponse
    },
    showSave: async (options) => {
      dialogs.push(options)
      return choose === null ? { canceled: true, filePath: '' } : { canceled: false, filePath: choose }
    },
    storeDir,
  })
  return { save: e.save, requests, dialogs }
}

describe('ap:exportRun in main', () => {
  it('[F3.7c-AC3] writes the engine bytes with mode 0600 and no temporary left, and answers the base name', async () => {
    const out = join(dir, 'out.json')
    await writeFile(out, 'old', { mode: 0o644 })
    const { save, requests, dialogs } = exporter({ choose: out })
    expect(await save(RUN, 'json')).toEqual({ ok: true, name: 'out.json' })
    expect(new Uint8Array(await readFile(out))).toEqual(BYTES)
    if (process.platform !== 'win32') expect((await stat(out)).mode & 0o777).toBe(0o600)
    expect((await readdir(dir)).sort()).toEqual(['out.json', 'runs'])
    expect(requests).toEqual([{ url: `http://127.0.0.1:4100/runs/${RUN}/export?format=json`, headers: { Authorization: 'Bearer tok' } }])
    expect(dialogs[0]!.defaultPath).toBe(`run-${RUN}.json`)
    expect(dialogs[0]!.filters[0]!.extensions).toEqual(['json'])
  })

  it('[F3.7c-AC3] a cancelled dialog writes nothing and is not an error', async () => {
    const { save, dialogs } = exporter()
    expect(await save(RUN, 'csv')).toEqual({ ok: false, canceled: true })
    expect(dialogs[0]!.defaultPath).toBe(`run-${RUN}.csv`)
    expect(await readdir(dir)).toEqual(['runs'])
  })

  it('[F3.7c-AC3] refuses a target inside the run store, also through a symlink', async () => {
    await symlink(join(storeDir, RUN), join(dir, 'link'), 'junction')
    for (const choose of [join(storeDir, 'x.json'), join(storeDir, RUN, 'events.jsonl'), join(dir, 'link', 'x.json')]) {
      expect(await exporter({ choose }).save(RUN, 'json')).toMatchObject({ ok: false, code: 'inside_store' })
    }
    expect(await readdir(join(storeDir, RUN))).toEqual([])
  })

  it('[F3.7c-AC3] a failed write leaves no partial file and names no path', async () => {
    const taken = join(dir, 'taken')
    await mkdir(join(taken, 'child'), { recursive: true })
    for (const choose of [taken, join(dir, 'missing', 'out.json')]) {
      const result = await exporter({ choose }).save(RUN, 'json')
      expect(result).toMatchObject({ ok: false, code: 'write_failed' })
      expect(JSON.stringify(result)).not.toContain(dir)
    }
    expect((await readdir(dir)).sort()).toEqual(['runs', 'taken'])
  })

  it('[F3.7c-AC3] passes on the engine refusal and opens no dialog', async () => {
    const answer = () => new Response(JSON.stringify({ error: { code: 'run_running', message: 'run is still running; export after it finishes' } }), { status: 409 })
    const { save, dialogs } = exporter({ choose: join(dir, 'x.json'), answer })
    expect(await save(RUN, 'json')).toEqual({ ok: false, code: 'run_running', message: 'run is still running; export after it finishes' })
    expect(dialogs).toEqual([])
  })

  it('[F3.7c-AC3] says so when there is no engine or it does not answer', async () => {
    expect(await exporter({ endpoint: null }).save(RUN, 'json')).toMatchObject({ ok: false, code: 'unavailable' })
    const dead = exporter({
      answer: () => {
        throw new Error('ECONNREFUSED 127.0.0.1:4100')
      },
    })
    expect(await dead.save(RUN, 'json')).toEqual({ ok: false, code: 'unavailable', message: 'The engine did not answer.' })
  })

  it('[F3.7c-AC3] refuses malformed ids and formats before any request', async () => {
    const { save, requests, dialogs } = exporter({ choose: join(dir, 'x') })
    const bad: [unknown, unknown][] = [
      ['../etc', 'json'],
      ['', 'json'],
      [`${RUN}/export`, 'json'],
      ['%2e%2e', 'json'],
      ['r'.repeat(129), 'json'],
      [7, 'json'],
      [RUN, 'xml'],
      [RUN, 'json&output=x'],
      [RUN, 'toString'],
      [RUN, undefined],
    ]
    for (const [id, format] of bad) expect(await save(id, format)).toMatchObject({ ok: false, code: 'invalid' })
    expect([requests, dialogs]).toEqual([[], []])
  })

  it('[F3.7c-AC3] keeps the export route off the renderer request allow-list', () => {
    expect(isAllowed('GET', `/runs/${RUN}/export`)).toBe(false)
    expect(isAllowed('GET', `/runs/${RUN}/export?format=json`)).toBe(false)
  })
})
