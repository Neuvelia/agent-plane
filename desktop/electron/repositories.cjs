'use strict'
// The repository list (F2.13, ADR-0063), kept in the user's data directory by
// the main process. A folder reaches the engine only from the native dialog or
// from this file; the renderer addresses entries by id and is told each entry's
// status and canonical root as display text. Grants are the sidecar's, live only
// in memory and are rebuilt from the file at every sidecar start.
const fs = require('node:fs')
const path = require('node:path')
const crypto = require('node:crypto')

const MAX = 50

// Codes the engine returns with 422 (ADR-0063); anything else counts as unknown.
const REFUSALS = ['missing', 'not_accessible', 'not_git_repository', 'not_repository_root', 'no_commit', 'git_unavailable']

const isText = (v) => typeof v === 'string' && v !== ''

// Bound on the engine's refusal message and the root's name passed to the renderer.
const DETAIL_MAX = 512

// A refusal never names a path (ADR-0063 decision 6). Anything that could be
// one, or part of one, is dropped here rather than shown: the root's name must
// be a single path element and the message must hold no separator.
const plainName = (v) => isText(v) && v.length <= DETAIL_MAX && v !== '.' && v !== '..' && !/[/\\\0]/.test(v)
const plainMessage = (v) => isText(v) && v.length <= DETAIL_MAX && !/[/\\\0]/.test(v)

/**
 * What a typed refusal adds (F2.13 requirement 3): the engine message, as
 * received, for every code, and the root folder's name for not_repository_root.
 */
function refusalDetail(code, body) {
  const detail = {}
  if (code === 'not_repository_root' && plainName(body.root_label)) detail.rootLabel = body.root_label
  if (plainMessage(body.error.message)) detail.message = body.error.message
  return detail
}

function readFile(file, io) {
  let text
  try {
    text = io.readFileSync(file, 'utf8')
  } catch (err) {
    // A missing file is a fresh start; an unreadable one is a reset.
    return err && err.code === 'ENOENT' ? { items: [], notice: null } : { items: [], notice: 'reset' }
  }
  try {
    const data = JSON.parse(text)
    if (!data || data.version !== 1 || !Array.isArray(data.items)) return { items: [], notice: 'reset' }
    const seen = new Set()
    const items = []
    for (const i of data.items) {
      if (!i || !isText(i.id) || !isText(i.path) || !path.isAbsolute(i.path) || typeof i.label !== 'string') continue
      if (seen.has(i.id) || items.some((k) => k.path === i.path)) continue
      seen.add(i.id)
      items.push({ id: i.id, path: i.path, label: i.label, ...(typeof i.addedAt === 'string' ? { addedAt: i.addedAt } : {}) })
    }
    return { items: items.slice(0, MAX), notice: null }
  } catch {
    return { items: [], notice: 'reset' }
  }
}

// Temp file and rename, mode 0600, like recents.cjs. True when the file is saved.
function writeFile(file, items, io) {
  const tmp = `${file}.${process.pid}.tmp`
  try {
    io.mkdirSync(path.dirname(file), { recursive: true })
    io.writeFileSync(tmp, JSON.stringify({ version: 1, items }), { mode: 0o600 })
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

/** Turns the sidecar's answer into one outcome: ready, refused (a code) or unknown. */
function outcomeOf(response) {
  const { status, body } = response
  if (status === 200 && body && isText(body.grant) && isText(body.root)) {
    return { kind: 'ready', grant: body.grant, root: body.root, label: isText(body.label) ? body.label : path.basename(body.root) }
  }
  const code = body && body.error && body.error.code
  if (status === 422 && REFUSALS.includes(code)) return { kind: 'refused', code, detail: refusalDetail(code, body) }
  if (status === 409 && code === 'too_many') return { kind: 'refused', code: 'too_many' }
  return { kind: 'unknown' }
}

/**
 * deps.request(method, path, body): the sidecar, main only; may reject when it is down.
 * deps.pickFolder(): the native folder dialog, resolves { canceled, filePaths }.
 * deps.randomId(), deps.fs: replaceable in tests.
 */
function createRepositories(file, deps) {
  const request = deps.request
  const pickFolder = deps.pickFolder
  const randomId = deps.randomId ?? (() => crypto.randomBytes(8).toString('hex'))
  const io = deps.fs ?? fs
  const now = deps.now ?? Date.now

  const loaded = readFile(file, io)
  let items = loaded.items // stored entries: { id, path, label, addedAt }
  let notice = loaded.notice // 'reset' until the next successful write
  let runtime = new Map() // id -> { status, grant? }; never persisted
  let queue = Promise.resolve()

  // Adds, removals and re-checks run one at a time, so two of them never
  // interleave their sidecar calls or their file writes.
  function serial(task) {
    const run = queue.then(task, task)
    queue = run.then(() => undefined, () => undefined)
    return run
  }

  // The sidecar's grants die with its process: nothing is ready until it answers again.
  function forgetGrants() {
    runtime = new Map()
  }

  const statusOf = (id) => runtime.get(id)?.status ?? 'unknown'
  const view = (i) => ({ id: i.id, label: i.label, status: statusOf(i.id), path: i.path, ...runtime.get(i.id)?.detail })
  const snapshot = () => ({ items: items.map(view), notice })

  async function register(folder) {
    try {
      return outcomeOf(await request('POST', '/repositories/grants', { path: folder }))
    } catch {
      // thrown: the sidecar is down or the connection failed
      return { kind: 'unknown', unreachable: true }
    }
  }

  async function revoke(grant) {
    try {
      await request('DELETE', `/repositories/grants/${encodeURIComponent(grant)}`)
    } catch {
      // 404 and an unreachable engine both leave nothing to revoke: grants die with the process
    }
  }

  function record(id, outcome) {
    if (outcome.kind === 'ready') runtime.set(id, { status: 'ready', grant: outcome.grant })
    else if (outcome.kind === 'refused' && outcome.code !== 'too_many') runtime.set(id, { status: outcome.code, detail: outcome.detail })
    else runtime.set(id, { status: 'unknown' })
  }

  // A stored root that now resolves elsewhere (say, replaced by a symlink to
  // another repository) is no longer itself a root: the entry stops being ready
  // rather than silently pointing at a different repository.
  function sameRoot(item, outcome) {
    if (outcome.kind !== 'ready' || outcome.root === item.path) return outcome
    return { kind: 'refused', code: 'not_repository_root' }
  }

  // Registers every stored entry in file order. After a request that throws (the
  // engine is down) the rest are not asked and stay unknown; a bad answer for one
  // entry does not stop the others.
  async function registerEach() {
    let reachable = true
    for (const item of items) {
      const outcome = reachable ? await register(item.path) : { kind: 'unknown' }
      if (outcome.unreachable) reachable = false
      record(item.id, sameRoot(item, outcome))
    }
  }

  function save(next) {
    if (!writeFile(file, next, io)) return false
    items = next
    notice = null
    return true
  }

  async function addChosen(folder) {
    const outcome = await register(folder)
    if (outcome.kind === 'unknown') return { ok: false, reason: 'unknown' }
    if (outcome.kind === 'refused') {
      // The engine drops a held root that fails validation: the listed entry is no longer ready.
      const listed = items.find((i) => i.path === folder)
      if (listed) record(listed.id, outcome)
      return { ok: false, reason: outcome.code, ...outcome.detail }
    }
    const known = items.find((i) => i.path === outcome.root)
    if (known) {
      record(known.id, outcome)
      return { ok: true, entry: view(known) }
    }
    if (items.length >= MAX) {
      await revoke(outcome.grant)
      return { ok: false, reason: 'too_many' }
    }
    const entry = { id: randomId(), path: outcome.root, label: outcome.label, addedAt: new Date(now()).toISOString() }
    if (!save([...items, entry])) {
      await revoke(outcome.grant)
      return { ok: false, reason: 'not_saved' }
    }
    record(entry.id, outcome)
    return { ok: true, entry: view(entry) }
  }

  return {
    /** Entries in file order with their runtime status, and the one-time notice. */
    list: snapshot,

    /** Native dialog, then the engine decides. Cancel changes nothing. */
    async add() {
      const picked = await pickFolder()
      const folder = picked && !picked.canceled && picked.filePaths ? picked.filePaths[0] : undefined
      if (!isText(folder)) return { ok: false, reason: 'cancelled' }
      return serial(() => addChosen(folder))
    },

    /** Drops the entry and revokes its grant. Ids only: any other string is just unknown. */
    remove(id) {
      return serial(async () => {
        const entry = typeof id === 'string' ? items.find((i) => i.id === id) : undefined
        if (!entry) return { ok: false, reason: 'not_found' }
        const grant = runtime.get(entry.id)?.grant
        if (!save(items.filter((i) => i.id !== entry.id))) return { ok: false, reason: 'not_saved' }
        runtime.delete(entry.id)
        const shared = grant && items.some((i) => runtime.get(i.id)?.grant === grant)
        if (grant && !shared) await revoke(grant)
        return { ok: true }
      })
    },

    /** "Check again": every entry is registered again; one that fails stays listed with its code. */
    recheck() {
      return serial(async () => {
        await registerEach()
        return snapshot()
      })
    },

    /** After every sidecar start: its grants are gone, so nothing is ready until it answers. */
    registerAll() {
      forgetGrants()
      return serial(async () => {
        await registerEach()
        return snapshot()
      })
    },

    /** The sidecar exited: every entry is unknown and no grant is held. */
    forgetGrants,

    /** Main only (F2.14): the canonical root of a ready entry. Never expose this to the renderer. */
    rootOf(id) {
      const entry = typeof id === 'string' ? items.find((i) => i.id === id) : undefined
      return entry && statusOf(entry.id) === 'ready' ? entry.path : undefined
    },
  }
}

module.exports = { createRepositories, MAX }
