'use strict'
// Settings, Agents as main holds it (F2.14 requirements 1, 2, 5 and 6). The
// renderer addresses rows by adapter id and receives only display data: the
// binary's base name, whether and where a path comes from, the model, the
// extra names and `{name, set}` pairs, with the reason code of a failed login
// shell read (ADR-0080) on a name that is not set. No path or environment value leaves
// this module through `view()` or a change result; a path enters only from the
// native dialog (deps.pickBinary) or from main's own PATH search that the
// person confirmed (deps.confirmConnect, ADR-0088).
const path = require('node:path')
const { codexBinFlags } = require('./capabilities.cjs')
const { findOnPath } = require('./findAgent.cjs')
const { fitsCatalogue, isSet, loadConfig, normalizeNames, saveConfig, validModel, validPath } = require('./agents.cjs')

const CODEX = 'codex'
const NOTHING = Object.freeze({ adapters: Object.freeze({}) })
const NO_LOGIN_SHELL = Object.freeze({ lookup: () => ({ set: false, reason: null }) })

/** The binary a sidecar start would pass for row: the chosen path, else Codex's deprecated fallback (requirement 5). */
function binaryOf(row, entry, env) {
  if (entry && entry.path) return { path: entry.path, source: 'chosen' }
  const fallback = row.id === CODEX ? codexBinFlags(env) : []
  return fallback.length === 2 ? { path: fallback[1], source: 'env_fallback' } : { path: null, source: 'none' }
}

/** The adapter's agent environment names (ADR-0062 decision 4): provider names plus extra names, without repeats. */
const agentNamesOf = (row, entry) => [...new Set([...row.providerEnv, ...((entry && entry.env) || [])])]

/**
 * deps.pickBinary(): the native file dialog, resolves { canceled, filePaths }.
 * deps.env: main's own environment, read for `set` flags, the fallback and PATH.
 * deps.platform and deps.stat: what the PATH search runs on.
 * deps.confirmConnect(display, path): the native confirmation, resolves true only for its confirm button.
 * deps.loginShell: lookup(name) of loginShell.cjs, for names main's environment lacks (optional).
 * deps.fs: replaceable in tests.
 */
function createAgentSettings(file, deps) {
  const env = deps.env
  const loginShell = deps.loginShell ?? NO_LOGIN_SHELL
  const loaded = loadConfig(file, deps.fs)
  let stored = loaded.config // the file as read or last written
  let unreadable = loaded.ignored
  let catalogue = null // null until read, or when `adapters --json` failed
  let catalogueState = 'unread'
  let invalid = new Set() // adapters dropped after `serve` exited 2 (Failure behavior)
  let pending = false

  // A file naming an id outside the engine's table, or a model on a row
  // without an option, is ignored as a whole.
  const ignored = () => unreadable || (catalogue !== null && !fitsCatalogue(stored, catalogue))
  const config = () => (ignored() ? NOTHING : stored)
  const rowOf = (id) => (catalogue && typeof id === 'string' ? catalogue.find((r) => r.id === id) : undefined)

  /** `{name, set}`, plus `reason` when the name is not set and the login shell could not be read (ADR-0080 decision 3). */
  function envView(name) {
    if (isSet(env, name)) return { name, set: true }
    const login = loginShell.lookup(name)
    if (login.set) return { name, set: true }
    return login.reason ? { name, set: false, reason: login.reason } : { name, set: false }
  }

  function rowView(row) {
    const entry = config().adapters[row.id]
    const binary = binaryOf(row, entry, env)
    return {
      id: row.id,
      display: row.display,
      file: binary.path ? path.basename(binary.path) : null,
      source: binary.source,
      option: row.option ? { placeholder: row.option.placeholder } : null,
      model: (row.option && entry && entry.model) || null,
      extraNames: [...((entry && entry.env) || [])],
      providerNames: [...row.providerEnv],
      env: agentNamesOf(row, entry).map(envView),
      invalid: invalid.has(row.id),
    }
  }

  /** Applies change to a copy of the row's entry and writes the file; the row's invalid mark is cleared. */
  function update(id, change) {
    const row = rowOf(id)
    if (!row) return { ok: false, reason: 'unknown_adapter' }
    const adapters = { ...config().adapters }
    const entry = change({ ...(adapters[id] || {}) }, row)
    if (entry.reason) return { ok: false, reason: entry.reason }
    if (Object.keys(entry).length > 0) adapters[id] = entry
    else delete adapters[id]
    const next = { adapters }
    if (!saveConfig(file, next, deps.fs)) return { ok: false, reason: 'not_saved' }
    stored = next
    unreadable = false
    invalid.delete(id)
    return { ok: true }
  }

  return {
    /** Stores the table read before a sidecar start; null records that the read failed. */
    setCatalogue(next) {
      catalogue = next
      catalogueState = next ? 'ok' : 'failed'
    },
    /** The configuration a sidecar start uses: empty while the file is ignored. */
    config,
    /**
     * After a sidecar start with the configuration `used` (from config()):
     * which rows `serve` refused. A change saved after `used` was read still
     * waits for a restart.
     */
    started(refused, used) {
      invalid = new Set(refused)
      if (config() === used) pending = false
    },
    /** A change was saved but the sidecar could not restart yet ("applies after restart"). */
    markPending() {
      pending = true
    },
    view() {
      return { catalogue: catalogueState, ignored: ignored(), pending, adapters: (catalogue || []).map(rowView) }
    },
    async chooseBinary(id) {
      if (!rowOf(id)) return { ok: false, reason: 'unknown_adapter' }
      const picked = await deps.pickBinary()
      const chosen = picked && !picked.canceled && Array.isArray(picked.filePaths) ? picked.filePaths[0] : undefined
      if (chosen === undefined) return { ok: false, reason: 'cancelled' }
      if (!validPath(chosen)) return { ok: false, reason: 'invalid' }
      return update(id, (entry) => ({ ...entry, path: chosen }))
    },
    /** ADR-0088: the program named like the adapter's id, found on PATH and confirmed by the person. */
    async connectFound(id) {
      const row = rowOf(id)
      if (!row) return { ok: false, reason: 'unknown_adapter' }
      const found = findOnPath(row.id, { env, platform: deps.platform, stat: deps.stat })
      if (found === null) return { ok: false, reason: 'not_found' }
      if ((await deps.confirmConnect(row.display, found)) !== true) return { ok: false, reason: 'cancelled' }
      if (!validPath(found)) return { ok: false, reason: 'invalid' }
      return update(id, (entry) => ({ ...entry, path: found }))
    },
    clearBinary(id) {
      return update(id, ({ path: _dropped, ...rest }) => rest)
    },
    /** An empty string or null clears the model; the engine validates its format at sidecar start. */
    setModel(id, model) {
      return update(id, ({ model: _old, ...rest }, row) => {
        if (!row.option) return { reason: 'no_option' }
        if (model === null || model === '') return rest
        return validModel(model) ? { ...rest, model } : { reason: 'invalid' }
      })
    },
    setExtraNames(id, names) {
      return update(id, ({ env: _old, ...rest }) => {
        const normalized = normalizeNames(names)
        if (!normalized) return { reason: 'invalid' }
        return normalized.length > 0 ? { ...rest, env: normalized } : rest
      })
    },
  }
}

/**
 * Applies the result of a change on `settings` through the restart gate: a refused change is returned as it is; a
 * saved one restarts the sidecar now, or is marked pending when `gate` refuses (ADR-0060 decision 6).
 */
async function applyChange(settings, gate, result) {
  if (!result.ok) return result
  const restart = await gate.requestRestart()
  if (!restart.ok) settings.markPending()
  const applied = restart.ok ? 'restarted' : restart.reason === 'failed' ? 'failed' : 'pending'
  return { ok: true, applied, settings: settings.view() }
}

module.exports = { applyChange, createAgentSettings, binaryOf, agentNamesOf }
