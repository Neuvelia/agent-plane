import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { isAllowed } from '../electron/allowlist.cjs'
import { PREVIEW_BYTES, createArtifactReader, type ArtifactResponse } from '../electron/artifacts.cjs'

// F3.5 T5: the main-process read handler behind `ap:readArtifact`. The renderer
// passes two ids; main validates them, builds the route and the Range itself and
// returns at most the first MiB as text with its state (spec requirement 8).

const RUN = '0b6f4d2e-1c3a-4e5f-8a9b-0c1d2e3f4a5b'
const ART = `sha256-${'a'.repeat(64)}`

type Call = { url: string; headers: Record<string, string> }

function reader(answer: (call: Call) => Response | Promise<Response>, endpoint: { base: string; token: string } | null = { base: 'http://127.0.0.1:4100', token: 'tok' }) {
  const calls: Call[] = []
  const r = createArtifactReader({
    endpoint: async () => endpoint,
    fetch: async (url, init) => {
      const call = { url, headers: { ...init.headers } }
      calls.push(call)
      return (await answer(call)) as unknown as ArtifactResponse
    },
  })
  return { read: r.read, calls }
}

const text = (body: string | Uint8Array<ArrayBuffer>, init: ResponseInit) => new Response(body, init)

describe('ap:readArtifact in main', () => {
  it('[F3.5-AC1] refuses malformed or path-like ids before any request', async () => {
    const { read, calls } = reader(() => text('x', { status: 200 }))
    const bad: [unknown, unknown][] = [
      ['../etc', ART],
      ['', ART],
      [`${RUN}/artifacts`, ART],
      ['%2e%2e', ART],
      ['r'.repeat(129), ART],
      [7, ART],
      [RUN, 'sha256-ABC'],
      [RUN, `sha256-${'a'.repeat(63)}`],
      [RUN, `../${ART}`],
      [RUN, `${ART}?x=1`],
      [RUN, { id: ART }],
      [RUN, undefined],
    ]
    for (const [run, art] of bad) expect(await read(run, art), JSON.stringify([run, art])).toEqual({ state: 'invalid', status: 0 })
    expect(calls).toEqual([])
  })

  it('[F3.5-AC1] builds the route and sends its own token and a first-MiB Range', async () => {
    const { read, calls } = reader(() => text('hello\n', { status: 206, headers: { 'content-range': 'bytes 0-5/6' } }))
    expect(await read(RUN, ART)).toEqual({ state: 'available', status: 206, text: 'hello\n', shownBytes: 6, sizeBytes: 6, truncated: false })
    expect(calls).toEqual([{ url: `http://127.0.0.1:4100/runs/${RUN}/artifacts/${ART}`, headers: { Authorization: 'Bearer tok', Range: `bytes=0-${PREVIEW_BYTES - 1}` } }])
    expect(PREVIEW_BYTES).toBe(1024 * 1024)
  })

  it('[F3.5-AC1] reports a log longer than the preview as truncated with its whole size', async () => {
    const first = new Uint8Array(PREVIEW_BYTES).fill(0x61)
    const { read } = reader(() => text(first, { status: 206, headers: { 'content-range': `bytes 0-${PREVIEW_BYTES - 1}/3145728` } }))
    const got = await read(RUN, ART)
    expect(got).toMatchObject({ state: 'available', shownBytes: PREVIEW_BYTES, sizeBytes: 3145728, truncated: true })
  })

  it('[F3.5-AC1] never returns more than 1 MiB, even when the engine ignores the Range', async () => {
    const whole = new Uint8Array(3 * PREVIEW_BYTES).fill(0x62)
    const { read } = reader(() => text(whole, { status: 200, headers: { 'content-length': String(whole.length) } }))
    const got = await read(RUN, ART)
    expect(got.state).toBe('available')
    if (got.state !== 'available') return
    expect(got.text.length).toBe(PREVIEW_BYTES)
    expect(got).toMatchObject({ shownBytes: PREVIEW_BYTES, sizeBytes: whole.length, truncated: true })
  })

  it('does not show half of a UTF-8 character cut by the preview', async () => {
    const bytes = new Uint8Array(PREVIEW_BYTES).fill(0x61)
    bytes.set([0xc5], PREVIEW_BYTES - 1) // first byte of "ł", cut by the Range
    const { read } = reader(() => text(bytes, { status: 206, headers: { 'content-range': `bytes 0-${PREVIEW_BYTES - 1}/${PREVIEW_BYTES + 1}` } }))
    const got = await read(RUN, ART)
    if (got.state !== 'available') throw new Error(got.state)
    expect(got.text.endsWith('\uFFFD')).toBe(false)
    expect(got.text.length).toBe(PREVIEW_BYTES - 1)
  })

  it('[F3.5-AC2] maps the engine states: missing (404), corrupt (409), an unknown id and failures', async () => {
    const json = (status: number, body: unknown) => () => text(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
    expect(await reader(json(404, { error: { code: 'not_found' }, state: 'missing' })).read(RUN, ART)).toEqual({ state: 'missing', status: 404 })
    expect(await reader(json(409, { error: { code: 'corrupt' }, state: 'corrupt' })).read(RUN, ART)).toEqual({ state: 'corrupt', status: 409 })
    expect(await reader(json(404, { error: { code: 'not_found', message: 'unknown artifact' } })).read(RUN, ART)).toEqual({ state: 'unknown', status: 404 })
    expect(await reader(json(500, { error: { code: 'store' } })).read(RUN, ART)).toEqual({ state: 'unavailable', status: 500 })
    expect(await reader(() => Promise.reject(new Error('ECONNREFUSED'))).read(RUN, ART)).toEqual({ state: 'unavailable', status: 0 })
    expect(await reader(() => text('', { status: 200 }), null).read(RUN, ART)).toEqual({ state: 'unavailable', status: 0 })
  })

  it('[F3.5-AC1] takes no header, range or path from the renderer: the bridge passes two ids only', () => {
    const preload = readFileSync(new URL('../electron/preload.cjs', import.meta.url), 'utf8')
    const main = readFileSync(new URL('../electron/main.cjs', import.meta.url), 'utf8')
    expect(preload).toContain("readArtifact: (runId, artifactId) => ipcRenderer.invoke('ap:readArtifact', runId, artifactId)")
    expect(main).toContain("ipcMain.handle('ap:readArtifact', (_e, runId, artifactId) => artifacts.read(runId, artifactId))")
    // The generic request bridge still cannot reach the content route.
    expect(isAllowed('GET', `/runs/${RUN}/artifacts/${ART}`)).toBe(false)
  })
})
