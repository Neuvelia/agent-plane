'use strict'
// "Record run values" (ADR-0023, F2.3 E6), "Record file diffs" (ADR-0026,
// a separate switch, F2.10) and "Keep full Shell logs" (ADR-0074, F3.5
// requirement 10): main-process settings, off by default, that decide
// the flags `tarmind serve` is started with. All share the list of
// environment variables to hide. The renderer only ever sees the switches, the
// variable names and what is active in this session; environment values never
// leave this process.
const fs = require('node:fs')
const path = require('node:path')

const MAX_NAMES = 16
const NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
const DEFAULTS = Object.freeze({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false })
const KEYS = ['enabled', 'redactEnv', 'diffs', 'shellLogs', 'resumable']

/** Returns normalized settings, or { invalid } naming the first rejected entry. */
function validate(input) {
  if (!input || typeof input !== 'object' || Array.isArray(input)) return { invalid: 'settings' }
  const keys = Object.keys(input)
  if (keys.some((k) => !KEYS.includes(k))) return { invalid: 'settings' }
  if (typeof input.enabled !== 'boolean' || !Array.isArray(input.redactEnv)) return { invalid: 'settings' }
  // An absent `diffs`, `shellLogs` or `resumable` (a file saved before the switch existed) means off.
  if (input.diffs !== undefined && typeof input.diffs !== 'boolean') return { invalid: 'settings' }
  if (input.shellLogs !== undefined && typeof input.shellLogs !== 'boolean') return { invalid: 'settings' }
  if (input.resumable !== undefined && typeof input.resumable !== 'boolean') return { invalid: 'settings' }
  if (input.redactEnv.length > MAX_NAMES) return { invalid: 'too_many' }
  const names = []
  for (const name of input.redactEnv) {
    if (typeof name !== 'string' || !NAME.test(name)) return { invalid: typeof name === 'string' ? name.slice(0, 64) : 'settings' }
    if (!names.includes(name)) names.push(name)
  }
  return { settings: { enabled: input.enabled, redactEnv: names, diffs: input.diffs === true, shellLogs: input.shellLogs === true, resumable: input.resumable === true } }
}

function createRecordingSettings(file) {
  return {
    /** Missing, unreadable or invalid storage means the safe default: off. */
    load() {
      try {
        const data = JSON.parse(fs.readFileSync(file, 'utf8'))
        if (data && data.version === 1) {
          const { settings } = validate({ enabled: data.enabled, redactEnv: data.redactEnv, diffs: data.diffs, shellLogs: data.shellLogs, resumable: data.resumable })
          if (settings) return settings
        }
      } catch {
        // fall through to the default
      }
      return { ...DEFAULTS, redactEnv: [] }
    },
    /** Returns { ok: true, settings } or { ok: false, code, name? }. */
    save(input) {
      const { settings, invalid } = validate(input)
      if (!settings) return { ok: false, code: 'invalid', name: invalid }
      try {
        fs.mkdirSync(path.dirname(file), { recursive: true })
        const tmp = `${file}.${process.pid}.tmp`
        fs.writeFileSync(tmp, JSON.stringify({ version: 1, ...settings }), { mode: 0o600 })
        fs.renameSync(tmp, file)
      } catch {
        return { ok: false, code: 'save_failed' }
      }
      return { ok: true, settings }
    },
  }
}

/**
 * The flags for `tarmind serve`. Only set variables are passed, because
 * serve refuses to start on an unset --redact-env name. If any configured name
 * is unset, every kind of recording stays off for this session: values, file
 * contents and Shell logs are never recorded with a redaction list that
 * silently lost an entry. "Make runs resumable" (F3.3a, ADR-0097) stores
 * complete values and follows the same rule; it is never passed on Windows,
 * where no resume exists.
 */
function serveFlags(settings, env, platform = process.platform) {
  const args = []
  const missing = []
  for (const name of settings.redactEnv) {
    if (Object.prototype.hasOwnProperty.call(env, name) && env[name] !== undefined) args.push('--redact-env', name)
    else missing.push(name)
  }
  const recording = settings.enabled && missing.length === 0
  if (recording) args.push('--record-values')
  const diffs = settings.diffs === true && missing.length === 0
  if (diffs) args.push('--record-diffs')
  const shellLogs = settings.shellLogs === true && missing.length === 0
  if (shellLogs) args.push('--keep-shell-logs')
  const resumable = settings.resumable === true && missing.length === 0 && platform !== 'win32'
  if (resumable) args.push('--resumable')
  // `missing` explains why an enabled recording is off; with every switch off
  // there is nothing to explain, so it is reported only when one is on.
  const anyOn = settings.enabled || settings.diffs === true || settings.shellLogs === true || settings.resumable === true
  return { args, recording, diffs, shellLogs, resumable, missing: anyOn ? missing : [] }
}

module.exports = { createRecordingSettings, serveFlags, validate, MAX_NAMES }
