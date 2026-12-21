import * as nodeFs from 'node:fs'
import { mkdtempSync, readFileSync, rmSync, statSync, writeFileSync, existsSync, readdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { applyMaxConcurrency, concurrencyFlag, coreBound, createExecutionSettings, loadSaved } from '../electron/execution.cjs'
import type { CoreSource, ExecutionFs, ExecutionSettingsStore } from '../electron/execution.cjs'
import { createRestartGate, sidecarPlan } from '../electron/agentSidecar.cjs'

// F2.5i "Default max concurrency": Electron main's execution.json, the core bound and the
// serve argument, over a temporary folder and an injected core count (the `os` port).

let dir: string
let file: string
beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), 'ap-exec-'))
  file = join(dir, 'execution.json')
})
afterEach(() => rmSync(dir, { recursive: true, force: true }))

const cores = (n: unknown): CoreSource => ({ availableParallelism: () => n as number })
const store = (bound: unknown, fs?: ExecutionFs) => createExecutionSettings(file, { os: cores(bound), fs })
/** What a sidecar start does with the store: read the flag, start, record it. */
const start = (s: ExecutionSettingsStore) => {
  const flag = s.startFlag()
  s.started(flag)
  return flag
}
const snapshot = () => ({ bytes: readFileSync(file), mode: statSync(file).mode, mtime: statSync(file).mtimeMs, names: readdirSync(dir) })

describe('[F2.5i-AC1] execution.json format, validation and atomic write', () => {
  it('writes {"version":1,"maxConcurrency":N} with mode 0600 through a temporary file and a rename', () => {
    expect(store(8).save(3)).toEqual({ ok: true })
    expect(JSON.parse(readFileSync(file, 'utf8'))).toEqual({ version: 1, maxConcurrency: 3 })
    if (process.platform !== 'win32') expect(statSync(file).mode & 0o777).toBe(0o600)
    expect(readdirSync(dir)).toEqual(['execution.json'])
  })

  it('writes the temporary file in the same folder and renames it over the old file', () => {
    const calls: string[] = []
    const fs: ExecutionFs = {
      readFileSync: (f, e) => nodeFs.readFileSync(f, e),
      mkdirSync: (d, o) => nodeFs.mkdirSync(d, o),
      writeFileSync: (f, d, o) => {
        calls.push(`write ${f.startsWith(join(dir, 'execution.json.')) && f.endsWith('.tmp')} ${o.mode.toString(8)}`)
        nodeFs.writeFileSync(f, d, o)
      },
      renameSync: (a, b) => {
        calls.push(`rename ${b === file}`)
        nodeFs.renameSync(a, b)
      },
      rmSync: (f, o) => nodeFs.rmSync(f, o),
    }
    expect(store(8, fs).save(2)).toEqual({ ok: true })
    expect(calls).toEqual(['write true 600', 'rename true'])
  })

  it('replaces a leftover temporary file with a new one of mode 0600', () => {
    const tmp = `${file}.${process.pid}.tmp`
    writeFileSync(tmp, 'left over', { mode: 0o644 })
    expect(store(8).save(4)).toEqual({ ok: true })
    expect(JSON.parse(readFileSync(file, 'utf8'))).toEqual({ version: 1, maxConcurrency: 4 })
    if (process.platform !== 'win32') expect(statSync(file).mode & 0o777).toBe(0o600)
    expect(readdirSync(dir)).toEqual(['execution.json'])
  })

  it('a failed write keeps the old file and answers save_failed', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 5 }))
    const before = snapshot()
    const failing: ExecutionFs = { ...nodeFs, renameSync: () => { throw Object.assign(new Error('disk full'), { code: 'ENOSPC' }) } } as unknown as ExecutionFs
    expect(store(8, failing).save(2)).toEqual({ ok: false, code: 'save_failed' })
    expect(snapshot()).toEqual(before)
  })

  it('refuses anything but an integer from 1 to the bound and writes nothing', () => {
    for (const value of [0, -1, 1.5, 9, Number.NaN, Infinity, '3', null, undefined, true, [3], { n: 3 }]) {
      expect(store(8).save(value), String(value)).toEqual({ ok: false, code: 'invalid' })
    }
    expect(existsSync(file)).toBe(false)
  })

  it('loads a missing file as none and creates nothing', () => {
    expect(loadSaved(nodeFs, file)).toEqual({ state: 'none' })
    expect(existsSync(file)).toBe(false)
  })

  it('loads unreadable data, bad JSON, another version or a bad maxConcurrency as invalid, leaving the file as it is', () => {
    const bad = ['', 'not json', '[1]', 'null', '7', '{"maxConcurrency":3}', '{"version":2,"maxConcurrency":3}', '{"version":"1","maxConcurrency":3}', '{"version":1}', '{"version":1,"maxConcurrency":2.5}', '{"version":1,"maxConcurrency":"3"}', '{"version":1,"maxConcurrency":0}', '{"version":1,"maxConcurrency":-2}', '{"version":1,"maxConcurrency":null}']
    for (const text of bad) {
      writeFileSync(file, text, { mode: 0o600 })
      const before = snapshot()
      const s = store(8)
      expect(loadSaved(nodeFs, file), text).toEqual({ state: 'invalid' })
      expect(start(s), text).toEqual({ args: [], used: null, clamped: false })
      expect(s.view(), text).toMatchObject({ saved: null, file: 'invalid', used: null, clamped: false, pending: false })
      expect(snapshot(), text).toEqual(before)
    }
  })

  it('treats a folder in place of the file as unreadable, not missing', () => {
    nodeFs.mkdirSync(file)
    expect(loadSaved(nodeFs, file)).toEqual({ state: 'invalid' })
  })

  it('ignores keys other than version and maxConcurrency on load', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 3, later: { anything: true } }))
    expect(loadSaved(nodeFs, file)).toEqual({ state: 'ok', value: 3 })
  })
})

describe('[F2.5i-AC2] the core bound and the serve argument', () => {
  it('prefers availableParallelism, falls back to cpus().length only when it is absent', () => {
    expect(coreBound({ availableParallelism: () => 6, cpus: () => [1, 2] })).toBe(6)
    expect(coreBound({ cpus: () => [1, 2, 3] })).toBe(3)
  })

  it('is unknown when the answer is not a positive integer or the call fails', () => {
    for (const n of [0, -2, 1.5, Number.NaN, '4', undefined, null]) expect(coreBound(cores(n)), String(n)).toBeNull()
    expect(coreBound({ cpus: () => [] })).toBeNull()
    expect(coreBound({ availableParallelism: () => { throw new Error('no') } })).toBeNull()
    expect(coreBound({})).toBeNull()
  })

  it('passes no flag for no value, an invalid file or an unknown bound', () => {
    expect(concurrencyFlag({ state: 'none' }, 8)).toEqual({ args: [], used: null, clamped: false })
    expect(concurrencyFlag({ state: 'invalid' }, 8)).toEqual({ args: [], used: null, clamped: false })
    expect(concurrencyFlag({ state: 'ok', value: 3 }, null)).toEqual({ args: [], used: null, clamped: false })
  })

  it('passes --max-concurrency N as an argv pair for N up to the bound', () => {
    expect(concurrencyFlag({ state: 'ok', value: 1 }, 8)).toEqual({ args: ['--max-concurrency', '1'], used: 1, clamped: false })
    expect(concurrencyFlag({ state: 'ok', value: 8 }, 8)).toEqual({ args: ['--max-concurrency', '8'], used: 8, clamped: false })
  })

  it('reads the bound once per start, from the injected port', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 3 }))
    let asked = 0
    const s = createExecutionSettings(file, { os: { availableParallelism: () => (asked++, 8) } })
    expect(s.startFlag()).toEqual({ args: ['--max-concurrency', '3'], used: 3, clamped: false })
    expect(asked).toBe(1)
  })

  it('an unknown bound reports the saved value as not used, and refuses a save', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 3 }))
    const s = store(null)
    expect(start(s)).toEqual({ args: [], used: null, clamped: false })
    expect(s.view()).toEqual({ saved: 3, file: 'ok', cores: null, used: null, clamped: false, pending: false })
    expect(s.save(2)).toEqual({ ok: false, code: 'bound_unknown' })
  })

  it('reaches serve after the recording flags, in the sidecar plan', () => {
    const plan = sidecarPlan({ catalogue: null, config: { adapters: {} }, env: { PATH: '/usr/bin' }, recording: { enabled: false, redactEnv: [] }, exclude: new Set(), concurrency: ['--max-concurrency', '3'] })
    expect(plan.args).toEqual(['--max-concurrency', '3'])
    const none = sidecarPlan({ catalogue: null, config: { adapters: {} }, env: { PATH: '/usr/bin' }, recording: { enabled: false, redactEnv: [] }, exclude: new Set() })
    expect(none.args).toEqual([])
  })
})

/** A restart gate with a fake activeRuns and a restart that counts, as main builds it. */
function gate(state: 'none' | 'active' | 'unknown', restart: () => Promise<void>) {
  return createRestartGate({ activeRuns: async () => state, restart })
}

describe('[F2.5i-AC3] a save goes through the restart gate and never cancels a run', () => {
  it('refuses invalid values with invalid, writes nothing and does not restart', async () => {
    const s = store(4)
    start(s)
    let restarts = 0
    for (const value of [0, 5, 2.5, '2', null]) {
      expect(await applyMaxConcurrency(s, gate('none', async () => void restarts++), value)).toEqual({ ok: false, code: 'invalid' })
    }
    expect(existsSync(file)).toBe(false)
    expect(restarts).toBe(0)
  })

  it('restarts at once when no run is active; the new start uses the value', async () => {
    const s = store(4)
    start(s)
    const result = await applyMaxConcurrency(s, gate('none', async () => void start(s)), 3)
    expect(result).toEqual({ ok: true, applied: 'restarted', settings: { saved: 3, file: 'ok', cores: 4, used: 3, clamped: false, pending: false } })
  })

  it('answers pending with the reason while runs are active or unknown, and cancels nothing', async () => {
    for (const [state, reason] of [['active', 'runs_active'], ['unknown', 'unknown']] as const) {
      rmSync(file, { force: true })
      const s = store(4)
      start(s)
      let restarts = 0
      const result = await applyMaxConcurrency(s, gate(state, async () => void restarts++), 3)
      expect(result).toEqual({ ok: true, applied: 'pending', reason, settings: { saved: 3, file: 'ok', cores: 4, used: null, clamped: false, pending: true } })
      expect(restarts).toBe(0)
    }
  })

  it('answers pending while a restart is busy or a run start is unanswered', async () => {
    const s = store(4)
    start(s)
    let release = () => {}
    const busyGate = createRestartGate({ activeRuns: async () => 'none', restart: () => new Promise<void>((resolve) => (release = resolve)) })
    const first = busyGate.requestRestart()
    expect(await applyMaxConcurrency(s, busyGate, 2)).toMatchObject({ ok: true, applied: 'pending', reason: 'busy' })
    release()
    await first

    const startGate = createRestartGate({ activeRuns: async () => 'none', restart: async () => {} })
    let answer = () => {}
    const run = startGate.startRun(() => new Promise<{ status: number }>((resolve) => (answer = () => resolve({ status: 202 }))))
    expect(await applyMaxConcurrency(s, startGate, 3)).toMatchObject({ ok: true, applied: 'pending', reason: 'runs_active' })
    answer()
    expect(await run).toEqual({ status: 202 })
  })

  it('answers failed when the new engine does not start; the saved value waits for the next start', async () => {
    const s = store(4)
    start(s)
    const result = await applyMaxConcurrency(s, gate('none', async () => { throw new Error('serve exited') }), 3)
    expect(result).toMatchObject({ ok: true, applied: 'failed', settings: { saved: 3, used: null, pending: true } })
  })

  it('saving the value already in use answers restarted without a restart', async () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 3 }))
    const s = store(4)
    start(s)
    let restarts = 0
    expect(await applyMaxConcurrency(s, gate('none', async () => void restarts++), 3)).toMatchObject({ ok: true, applied: 'restarted', settings: { used: 3, pending: false } })
    expect(restarts).toBe(0)
  })

  it('derives pending from the saved value against the value in use, the same on a second read (renderer reload)', async () => {
    const s = store(4)
    start(s)
    await applyMaxConcurrency(s, gate('active', async () => {}), 2)
    expect(s.view()).toEqual(s.view())
    expect(s.view()).toMatchObject({ saved: 2, used: null, pending: true })
    // A new app start (a new store) passes the saved value and clears pending.
    const next = store(4)
    expect(start(next)).toEqual({ args: ['--max-concurrency', '2'], used: 2, clamped: false })
    expect(next.view()).toMatchObject({ saved: 2, used: 2, pending: false })
  })

  it('a save refused by the bound check leaves a pending change as it was', async () => {
    const s = store(4)
    start(s)
    await applyMaxConcurrency(s, gate('active', async () => {}), 2)
    expect(await applyMaxConcurrency(s, gate('none', async () => {}), 9)).toEqual({ ok: false, code: 'invalid' })
    expect(s.view()).toMatchObject({ saved: 2, pending: true })
  })
})

describe('[F2.5i-AC7] a saved value above the core count is clamped for the session; the file is untouched', () => {
  it('with maxConcurrency 8 and a bound of 4 passes exactly --max-concurrency 4 and reports clamped', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 8 }), { mode: 0o600 })
    const before = snapshot()
    const s = store(4)
    expect(start(s).args).toEqual(['--max-concurrency', '4'])
    expect(s.view()).toEqual({ saved: 8, file: 'ok', cores: 4, used: 4, clamped: true, pending: false })
    expect(snapshot()).toEqual(before)
  })

  it('with a bound of 8 or more the same file passes --max-concurrency 8, not clamped', () => {
    writeFileSync(file, JSON.stringify({ version: 1, maxConcurrency: 8 }), { mode: 0o600 })
    for (const bound of [8, 16]) {
      const s = store(bound)
      expect(start(s).args).toEqual(['--max-concurrency', '8'])
      expect(s.view()).toMatchObject({ saved: 8, used: 8, clamped: false })
    }
  })
})

describe('[F2.5i-AC8] a one-core computer with no saved value keeps the serve default', () => {
  it('passes no --max-concurrency, reports used null and creates no file', () => {
    const s = store(1)
    expect(start(s)).toEqual({ args: [], used: null, clamped: false })
    expect(s.view()).toEqual({ saved: null, file: 'none', cores: 1, used: null, clamped: false, pending: false })
    expect(existsSync(file)).toBe(false)
    expect(readdirSync(dir)).toEqual([])
  })
})
