import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, expect, it, vi } from 'vitest'
import { parseCatalogue } from '../electron/agents.cjs'
import { applyChange, createAgentSettings } from '../electron/agentSettings.cjs'
import { activeRuns, createRestartGate } from '../electron/agentSidecar.cjs'
import { CONFIRM, connectDialog, findOnPath } from '../electron/findAgent.cjs'

// "Connect" for an agent found on PATH (F2.14 requirement 1a, ADR-0088).
const catalogue = parseCatalogue(readFileSync(join(__dirname, 'fixtures', 'adapters-catalogue.json'), 'utf8'))!
const executable = { isFile: () => true, mode: 0o100755 }
/** A file table standing in for stat, so the search rules run on any host. */
const statOf = (files: Record<string, { isFile(): boolean; mode: number }>) =>
  vi.fn((file: string) => {
    const info = files[file]
    if (!info) throw Object.assign(new Error('ENOENT'), { code: 'ENOENT' })
    return info
  })

function settings(opts: { files?: Record<string, { isFile(): boolean; mode: number }>; confirm?: boolean } = {}) {
  const file = join(mkdtempSync(join(tmpdir(), 'ap-connect-')), 'agents.json')
  const stat = statOf(opts.files ?? { '/opt/agents/claude': executable })
  const confirmConnect = vi.fn(async () => opts.confirm ?? true)
  const s = createAgentSettings(file, {
    env: { PATH: '/usr/bin:/opt/agents' },
    platform: 'linux',
    stat,
    confirmConnect,
    pickBinary: async () => ({ canceled: true, filePaths: [] }),
  })
  s.setCatalogue(catalogue)
  return { s, file, stat, confirmConnect }
}

// Saved paths must satisfy the host's absolute-path rule; Windows runs no agent adapter.
const posixHost = process.platform !== 'win32'

describe('PATH search', () => {
  const search = (path: string | undefined, files: Parameters<typeof statOf>[0]) => findOnPath('claude', { env: { PATH: path }, platform: 'linux', stat: statOf(files) })

  it('[F2.14-AC11] takes the first regular executable file in PATH order', () => {
    expect(search('/a:/b:/c', { '/b/claude': executable, '/c/claude': executable })).toBe('/b/claude')
  })

  it('[F2.14-AC11] skips a directory and a file that is not executable', () => {
    const files = { '/dir/claude': { isFile: () => false, mode: 0o40755 }, '/plain/claude': { isFile: () => true, mode: 0o100644 } }
    expect(search('/dir:/plain', files)).toBeNull()
    expect(search('/dir:/plain:/ok', { ...files, '/ok/claude': executable })).toBe('/ok/claude')
  })

  it('[F2.14-AC11] never looks at an empty or relative PATH entry', () => {
    const stat = statOf({ claude: executable, 'bin/claude': executable })
    expect(findOnPath('claude', { env: { PATH: ':bin:.::../x' }, platform: 'linux', stat })).toBeNull()
    expect(stat).not.toHaveBeenCalled()
    expect(search(undefined, {})).toBeNull()
    expect(search('', {})).toBeNull()
  })

  it('[F2.14-AC11] looks nowhere on a system without agent adapters', () => {
    const stat = statOf({ '/a/claude': executable })
    expect(findOnPath('claude', { env: { PATH: '/a' }, platform: 'win32', stat })).toBeNull()
    expect(stat).not.toHaveBeenCalled()
  })

  it.skipIf(!posixHost)('[F2.14-AC11] finds a real executable by stat without running it', () => {
    const dir = mkdtempSync(join(tmpdir(), 'ap-path-'))
    const marker = join(dir, 'ran')
    writeFileSync(join(dir, 'claude'), `#!/bin/sh\ntouch '${marker}'\n`)
    chmodSync(join(dir, 'claude'), 0o755)
    mkdirSync(join(dir, 'codex'))
    expect(findOnPath('claude', { env: { PATH: dir }, platform: 'linux' })).toBe(join(dir, 'claude'))
    expect(findOnPath('codex', { env: { PATH: dir }, platform: 'linux' })).toBeNull()
    expect(existsSync(marker)).toBe(false)
  })
})

describe('connect a found agent in main', () => {
  it.skipIf(!posixHost)('[F2.14-AC11] saves the found program after the confirmation and returns no path', async () => {
    const { s, file, confirmConnect } = settings()
    const result = await s.connectFound('claude')
    expect(result).toEqual({ ok: true })
    expect(confirmConnect.mock.calls).toEqual([['Claude Code', '/opt/agents/claude']])
    expect(JSON.parse(readFileSync(file, 'utf8')).adapters).toEqual({ claude: { path: '/opt/agents/claude' } })
    const view = s.view()
    expect(view.adapters.find((r) => r.id === 'claude')).toMatchObject({ file: 'claude', source: 'chosen' })
    expect(JSON.stringify([result, view])).not.toContain('/opt/agents')
  })

  it('[F2.14-AC11] Cancel saves nothing', async () => {
    const { s, file } = settings({ confirm: false })
    expect(await s.connectFound('claude')).toEqual({ ok: false, reason: 'cancelled' })
    expect(existsSync(file)).toBe(false)
  })

  it('[F2.14-AC11] a program that is not there asks nothing', async () => {
    const { s, file, confirmConnect } = settings({ files: {} })
    expect(await s.connectFound('claude')).toEqual({ ok: false, reason: 'not_found' })
    expect(confirmConnect).not.toHaveBeenCalled()
    expect(existsSync(file)).toBe(false)
  })

  it('[F2.14-AC11] only an id of the engine table is looked up', async () => {
    const { s, stat, confirmConnect } = settings()
    for (const id of ['sh', '../claude', '/bin/sh', '', undefined, 7, { id: 'claude' }]) {
      expect(await s.connectFound(id)).toEqual({ ok: false, reason: 'unknown_adapter' })
    }
    expect(stat).not.toHaveBeenCalled()
    expect(confirmConnect).not.toHaveBeenCalled()
  })

  it.skipIf(!posixHost)('[F2.14-AC11] while a run is active the change is saved and waits for a restart', async () => {
    const { s, file } = settings()
    const restart = vi.fn(async () => {})
    const gate = createRestartGate({ activeRuns: () => activeRuns(async () => ({ status: 200, body: { runs: [{ status: 'running' }] } }), () => true), restart })
    expect(await applyChange(s, gate, await s.connectFound('claude'))).toMatchObject({ ok: true, applied: 'pending', settings: { pending: true } })
    expect(restart).not.toHaveBeenCalled()
    expect(existsSync(file)).toBe(true)
  })

  it('[F2.14-AC11] the confirmation names the product and the path, and Cancel is the default', () => {
    const en = connectDialog('Claude Code', '/opt/agents/claude', 'en-US')
    expect(en).toMatchObject({ buttons: ['Cancel', 'Connect'], defaultId: 0, cancelId: 0, message: 'Connect Claude Code?' })
    expect(en.buttons[CONFIRM]).toBe('Connect')
    expect(en.detail).toContain('/opt/agents/claude')
    const pl = connectDialog('Claude Code', '/opt/agents/claude', 'pl')
    expect(pl).toMatchObject({ buttons: ['Anuluj', 'Podłącz'], defaultId: 0, cancelId: 0 })
    expect(pl.detail).toContain('/opt/agents/claude')
  })

  it.skipIf(!posixHost)('[F2.14-AC11] a confirmed program restarts the engine at once when nothing runs, and a refusal restarts nothing', async () => {
    const { s } = settings()
    const restart = vi.fn(async () => {})
    const gate = createRestartGate({ activeRuns: async () => 'none', restart })
    expect(await applyChange(s, gate, { ok: false, reason: 'cancelled' })).toEqual({ ok: false, reason: 'cancelled' })
    expect(restart).not.toHaveBeenCalled()
    expect(await applyChange(s, gate, await s.connectFound('claude'))).toMatchObject({ ok: true, applied: 'restarted' })
    expect(restart).toHaveBeenCalledTimes(1)
  })

  it('[F2.14-AC11] main saves only for the confirm button and applies it like a chosen program', () => {
    const main = readFileSync(join(__dirname, '..', 'electron', 'main.cjs'), 'utf8')
    expect(main).toContain(').response === CONFIRM')
    expect(main).toContain('applyAgentChange(await agentSettings.connectFound(id))')
  })
})
