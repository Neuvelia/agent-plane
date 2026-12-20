'use strict'
// Agent configuration for desktop-started runs (F2.14, ADR-0060, ADR-0062).
//
// `agents.json` in user data holds, per adapter id, the binary chosen in the
// native dialog, the OpenCode model and extra environment names. It never holds
// an environment value. The adapter table and its provider names come from the
// engine (`agentplane adapters --json`), read before each sidecar start. The
// only copy is `knownProviderEnv.json`, the provider catalogue's names, used
// solely to strip them when that read fails (owner decision 2026-12-20,
// superseding option C) and pinned to the engine by a Go test. This module is pure apart from the file and
// the one catalogue process: main.cjs wires it to the sidecar and IPC.
const childProcess = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { isAbsolutePath } = require('./capabilities.cjs')

const MAX_FILE_BYTES = 64 * 1024
const MAX_PATH = 4096
const MAX_MODEL = 4096
const MAX_NAMES = 16
const NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
const ADAPTER_ID = /^[a-z][a-z0-9-]{0,63}$/
const FLAG = /^[a-z][a-z0-9-]{0,63}$/
const CATALOGUE_TIMEOUT_MS = 10_000
const ENTRY_KEYS = ['path', 'model', 'env']

const isPlainObject = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)
const own = (object, key) => Object.prototype.hasOwnProperty.call(object, key)
const isSet = (env, name) => own(env, name) && typeof env[name] === 'string'

// ---- catalogue (`agentplane adapters --json`, ADR-0062 decision 2) ----

function parseRow(row) {
  if (!isPlainObject(row) || typeof row.id !== 'string' || !ADAPTER_ID.test(row.id)) return null
  if (typeof row.display !== 'string' || row.bin_flag !== `${row.id}-bin` || !Array.isArray(row.provider_env)) return null
  if (!row.provider_env.every((n) => typeof n === 'string' && NAME.test(n))) return null
  let option = null
  if (row.option !== null) {
    if (!isPlainObject(row.option) || typeof row.option.flag !== 'string' || !FLAG.test(row.option.flag) || typeof row.option.placeholder !== 'string') return null
    option = { flag: row.option.flag, placeholder: row.option.placeholder }
  }
  return { id: row.id, display: row.display.slice(0, 128), binFlag: row.bin_flag, option, providerEnv: [...row.provider_env] }
}

/** The engine's adapter table from its JSON line, or null when it is not version 1 or any row is malformed. */
function parseCatalogue(text) {
  let doc
  try {
    doc = JSON.parse(text)
  } catch {
    return null
  }
  if (!isPlainObject(doc) || doc.version !== 1 || !Array.isArray(doc.adapters)) return null
  const rows = doc.adapters.map(parseRow)
  if (rows.some((r) => r === null)) return null
  if (new Set(rows.map((r) => r.id)).size !== rows.length) return null
  return rows
}

/**
 * Runs `<binary> adapters --json` with an empty environment, a 10 s bound and a
 * 64 KiB output cap. Resolves the catalogue, or null on any failure.
 * deps.execFile is replaceable in tests.
 */
function readCatalogue(binary, deps = {}) {
  const execFile = deps.execFile ?? childProcess.execFile
  return new Promise((resolve) => {
    try {
      execFile(binary, ['adapters', '--json'], { env: {}, timeout: CATALOGUE_TIMEOUT_MS, maxBuffer: MAX_FILE_BYTES, windowsHide: true }, (err, stdout) => {
        resolve(err ? null : parseCatalogue(String(stdout)))
      })
    } catch {
      resolve(null)
    }
  })
}

/** Every provider name of the table: the names the sidecar loses unless a configured adapter needs them. */
const catalogueNames = (catalogue) => [...new Set(catalogue.flatMap((row) => row.providerEnv))]

/**
 * The provider catalogue's names when `adapters --json` failed and main has no
 * table: every one is still removed from the sidecar's environment, so no
 * provider key stays there unredacted (spec Failure behavior, ADR-0062 owner
 * decision of 2026-12-20). The table, when read, stays the source of truth.
 * cmd/agentplane/knownproviderenv_test.go fails when this list and the
 * engine's table diverge.
 */
const KNOWN_PROVIDER_ENV = Object.freeze([...require('./knownProviderEnv.json').provider_env])

// ---- agents.json (F2.14 requirement 2) ----

const validPath = (v) => typeof v === 'string' && v !== '' && v.length <= MAX_PATH && !v.includes('\0') && isAbsolutePath(v, process.platform)
const validModel = (v) => typeof v === 'string' && v !== '' && v.length <= MAX_MODEL && !v.includes('\0')

/** Normalized extra names (duplicates dropped), or null when any name is invalid or there are too many. */
function normalizeNames(names) {
  if (!Array.isArray(names) || names.length > MAX_NAMES) return null
  if (!names.every((n) => typeof n === 'string' && NAME.test(n))) return null
  return [...new Set(names)]
}

function normalizeEntry(entry) {
  if (!isPlainObject(entry) || Object.keys(entry).some((k) => !ENTRY_KEYS.includes(k))) return null
  const out = {}
  if (own(entry, 'path')) {
    if (!validPath(entry.path)) return null
    out.path = entry.path
  }
  if (own(entry, 'model')) {
    if (!validModel(entry.model)) return null
    out.model = entry.model
  }
  if (own(entry, 'env')) {
    const names = normalizeNames(entry.env)
    if (!names) return null
    if (names.length > 0) out.env = names
  }
  return out
}

/** The normalized config `{ adapters }`, or null when anything in the document is invalid. */
function validateConfig(doc) {
  if (!isPlainObject(doc) || Object.keys(doc).some((k) => k !== 'version' && k !== 'adapters')) return null
  if (doc.version !== 1 || !isPlainObject(doc.adapters)) return null
  const adapters = {}
  for (const [id, entry] of Object.entries(doc.adapters)) {
    const normalized = ADAPTER_ID.test(id) ? normalizeEntry(entry) : null
    if (!normalized) return null
    if (Object.keys(normalized).length > 0) adapters[id] = normalized
  }
  return { adapters }
}

/**
 * True when every configured id is a row of the engine's table and a model is
 * set only on a row that has an option (OpenCode). Otherwise the whole file is
 * ignored, like any other unknown key (F2.14 requirement 2).
 */
function fitsCatalogue(config, catalogue) {
  return Object.entries(config.adapters).every(([id, entry]) => {
    const row = catalogue.find((r) => r.id === id)
    return row !== undefined && (entry.model === undefined || row.option !== null)
  })
}

/**
 * Reads agents.json. `ignored` is true when the file exists but is unreadable,
 * oversized or invalid: it then counts as nothing configured.
 */
function loadConfig(file, io = fs) {
  let text
  try {
    if (io.statSync(file).size > MAX_FILE_BYTES) return { config: { adapters: {} }, ignored: true }
    text = io.readFileSync(file, 'utf8')
    // The file may have grown after the stat: bound what was actually read.
    if (Buffer.byteLength(text, 'utf8') > MAX_FILE_BYTES) return { config: { adapters: {} }, ignored: true }
  } catch (err) {
    return { config: { adapters: {} }, ignored: !(err && err.code === 'ENOENT') }
  }
  let config = null
  try {
    config = validateConfig(JSON.parse(text))
  } catch {
    config = null
  }
  return config ? { config, ignored: false } : { config: { adapters: {} }, ignored: true }
}

/** Temp file and rename, mode 0600. A failed write leaves the previous file as it was. */
function saveConfig(file, config, io = fs) {
  const text = JSON.stringify({ version: 1, adapters: config.adapters })
  if (Buffer.byteLength(text, 'utf8') > MAX_FILE_BYTES || !validateConfig(JSON.parse(text))) return false
  const tmp = `${file}.${process.pid}.tmp`
  try {
    io.mkdirSync(path.dirname(file), { recursive: true })
    // A stale temp file would keep its own mode: remove it and create a new one.
    io.rmSync(tmp, { force: true })
    io.writeFileSync(tmp, text, { mode: 0o600, flag: 'wx' })
    io.renameSync(tmp, file)
    return true
  } catch {
    try {
      io.rmSync(tmp, { force: true })
    } catch {
      // nothing more to clean up
    }
    return false
  }
}

module.exports = {
  parseCatalogue,
  readCatalogue,
  catalogueNames,
  KNOWN_PROVIDER_ENV,
  normalizeNames,
  validPath,
  validModel,
  validateConfig,
  fitsCatalogue,
  loadConfig,
  saveConfig,
  isSet,
  MAX_FILE_BYTES,
  MAX_NAMES,
}
