'use strict'
// "Default max concurrency" (F2.5i, ADR-0064 amendment of 2026-12-20): a
// main-process setting in `execution.json`, bounded by this computer's logical
// CPU cores, that becomes `serve --max-concurrency N` when the sidecar starts.
// The engine is unchanged: the flag stays both its default and its limit. The
// renderer is not trusted: main validates every value and builds the argv.
const nodeFs = require('node:fs')
const path = require('node:path')

const VERSION = 1
const FLAG = '--max-concurrency'

const isCount = (n) => Number.isInteger(n) && n >= 1

/**
 * The number of logical cores this process may use, or null when unknown.
 * `availableParallelism` follows the process's CPU affinity; `cpus().length`
 * is the fallback only when that function is absent (requirement 3).
 */
function coreBound(os) {
  try {
    const n = typeof os.availableParallelism === 'function' ? os.availableParallelism() : os.cpus().length
    return isCount(n) ? n : null
  } catch {
    return null
  }
}

/**
 * The saved value: { state: 'none' } for a missing file, { state: 'invalid' }
 * for anything unreadable or out of shape, else { state: 'ok', value }. Keys
 * other than `version` and `maxConcurrency` are ignored. Never writes.
 */
function loadSaved(fs, file) {
  let text
  try {
    text = fs.readFileSync(file, 'utf8')
  } catch (err) {
    return { state: err && err.code === 'ENOENT' ? 'none' : 'invalid' }
  }
  try {
    const data = JSON.parse(text)
    const valid = data !== null && typeof data === 'object' && !Array.isArray(data) && data.version === VERSION && isCount(data.maxConcurrency)
    return valid ? { state: 'ok', value: data.maxConcurrency } : { state: 'invalid' }
  } catch {
    return { state: 'invalid' }
  }
}

/**
 * The serve arguments for one start (requirement 4), a pure function of the
 * loaded file and the bound. `used` is the value passed, null for no flag.
 * No value, an invalid file and an unknown bound pass no flag, so serve keeps
 * its own default (2), also on a one-core computer (requirement 11). A value
 * above the bound passes the bound and is `clamped`; the file is not touched.
 */
function concurrencyFlag(saved, bound) {
  if (saved.state !== 'ok' || bound === null) return { args: [], used: null, clamped: false }
  const used = Math.min(saved.value, bound)
  return { args: [FLAG, String(used)], used, clamped: saved.value > bound }
}

/**
 * Writes `{"version":1,"maxConcurrency":N}` with mode 0600 through a temporary
 * file and a rename. A leftover temporary file is removed first and the new one
 * is created exclusively (`wx`), so its mode is always 0600 (as agents.cjs does).
 */
function writeSaved(fs, file, value) {
  const tmp = `${file}.${process.pid}.tmp`
  try {
    fs.mkdirSync(path.dirname(file), { recursive: true })
    fs.rmSync(tmp, { force: true })
    fs.writeFileSync(tmp, JSON.stringify({ version: VERSION, maxConcurrency: value }), { mode: 0o600, flag: 'wx' })
    fs.renameSync(tmp, file)
    return true
  } catch {
    try {
      fs.rmSync(tmp, { force: true })
    } catch {
      // the old file is still in place; a leftover temporary file is harmless
    }
    return false
  }
}

/**
 * The setting as main holds it. deps.os gives the core count (a port, so tests
 * inject it); deps.fs defaults to node:fs. `session` is what the running
 * sidecar was started with; null before the first start.
 */
function createExecutionSettings(file, deps) {
  const fs = deps.fs || nodeFs
  let session = null
  const bound = () => coreBound(deps.os)
  return {
    /** The arguments for the start about to happen: the file and the bound are read now. */
    startFlag: () => concurrencyFlag(loadSaved(fs, file), bound()),
    /** Records what a sidecar that started was given. */
    started(flag) {
      session = { used: flag.used }
    },
    /** `ap:executionSettings` (requirement 6). `pending` and `clamped` are derived from the file, the bound and the session. */
    view() {
      const saved = loadSaved(fs, file)
      const cores = bound()
      const now = concurrencyFlag(saved, cores)
      const used = session ? session.used : null
      const pending = session !== null && now.used !== used
      return { saved: saved.state === 'ok' ? saved.value : null, file: saved.state, cores, used, clamped: !pending && now.clamped, pending }
    },
    /** True when a sidecar is running with exactly what the file would pass now, so a restart would change nothing. */
    inUse() {
      return session !== null && concurrencyFlag(loadSaved(fs, file), bound()).used === session.used
    },
    /** Validates and writes; { ok: true } or { ok: false, code }. Nothing is written on a refusal. */
    save(value) {
      const cores = bound()
      if (cores === null) return { ok: false, code: 'bound_unknown' }
      if (typeof value !== 'number' || !Number.isInteger(value) || value < 1 || value > cores) return { ok: false, code: 'invalid' }
      return writeSaved(fs, file, value) ? { ok: true } : { ok: false, code: 'save_failed' }
    },
  }
}

/**
 * `ap:setMaxConcurrency` (requirement 5): saves, then applies through the F2.14
 * restart gate, which never cancels a run. A value the running sidecar already
 * uses answers `restarted` without a restart. A refused restart leaves the
 * change pending, with the gate's reason.
 */
async function applyMaxConcurrency(store, gate, value) {
  const saved = store.save(value)
  if (!saved.ok) return saved
  if (store.inUse()) return { ok: true, applied: 'restarted', settings: store.view() }
  const restart = await gate.requestRestart()
  if (restart.ok) return { ok: true, applied: 'restarted', settings: store.view() }
  if (restart.reason === 'failed') return { ok: true, applied: 'failed', settings: store.view() }
  return { ok: true, applied: 'pending', reason: restart.reason, settings: store.view() }
}

module.exports = { coreBound, loadSaved, concurrencyFlag, createExecutionSettings, applyMaxConcurrency }
