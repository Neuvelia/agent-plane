'use strict'
// Main-process handlers for choosing graph files (ADR-0021). The person picks a
// file in a native dialog; main registers its path with the sidecar as a grant
// and returns only a handle and the file name. The renderer never learns or
// supplies a path for writing, and /graphs/grants is not on its allowlist.
//
// A grant dies with its engine process, so the renderer holds a handle instead:
// main maps it to the current grant, translates it in every request and registers
// the held paths again after a restart (#505).
const crypto = require('node:crypto')
const fs = require('node:fs')
const path = require('node:path')

const FILTERS = [{ name: 'Graph', extensions: ['yaml', 'yml'] }]

function failure(r) {
  const e = r.body && r.body.error
  return { ok: false, code: (e && e.code) || 'unavailable', message: (e && e.message) || `request failed (${r.status})` }
}

/** The request keys through which the renderer names a graph. */
const GRANT_KEYS = ['grant', 'graph_grant']

/** The file a chosen path stands for, resolved as the engine does it: the directory, then the name. */
async function target(filePath) {
  try {
    return path.join(await fs.promises.realpath(path.dirname(filePath)), path.basename(filePath))
  } catch {
    return null
  }
}

/** How long one file may take to be registered again; a mount or engine that hangs must not hold up the restart. */
const REGISTER_TIMEOUT_MS = 5000

const issued = (r) => r.status === 201 && typeof r.body?.grant === 'string'

/**
 * deps.request(method, path, body) talks to the sidecar (main only).
 * deps.showOpen / deps.showSave(options) wrap the native dialogs.
 * deps.onLost(handles) tells the renderer which open graphs did not come back.
 * deps.restarted() settles when the restart under way is over.
 */
function createGraphHandlers({ request, showOpen, showSave, recents, onLost = () => {}, restarted = async () => {} }) {
  // handle -> { file: the path chosen, real: what it resolved to, grant: null while no engine holds it }
  const held = new Map()
  // Counts the engines that went away: a grant answered across one of them is dead.
  let engine = 0
  // Counts the pages that went away: a file chosen for one of them has no holder.
  let page = 0

  const revoke = (engineGrant) => request('DELETE', `/graphs/grants/${encodeURIComponent(engineGrant)}`)
  // For a grant nobody will use; nothing waits for the answer.
  const drop = (engineGrant) => void revoke(engineGrant).catch(() => undefined)

  // The grant of an engine that is still there when the answer is read.
  async function register(body) {
    for (;;) {
      const asked = engine
      const r = await request('POST', '/graphs/grants', body)
      if (asked === engine) return r
      await restarted()
      // It may have been answered by the new engine: do not leave it behind there.
      if (issued(r)) await revoke(r.body.grant).catch(() => undefined)
    }
  }

  // `chosenFor` is the page that asked, counted before its dialog opened.
  async function grant(filePath, mode, chosenFor) {
    const real = await target(filePath)
    const r = await register({ path: filePath, mode })
    if (!issued(r)) return failure(r)
    if (chosenFor !== page) {
      drop(r.body.grant)
      return { canceled: true }
    }
    const handle = crypto.randomBytes(16).toString('hex')
    held.set(handle, { file: filePath, real, grant: r.body.grant })
    if (mode === 'open') recents.add(filePath)
    return { ok: true, grant: handle, label: r.body.label, exists: r.body.exists === true }
  }

  // Gives the entry a new grant for the same file; false when the file is refused.
  // `wanted()` is asked after every wait, so an answer nobody waits for changes nothing.
  // A file that is not there (never saved, or deleted meanwhile) is granted for creation,
  // so saving meets the usual checks.
  async function regrant(entry, wanted) {
    const { file, real } = entry
    const same = async () => real !== null && (await target(file)) === real
    if (!(await same()) || !wanted()) return false
    let r = await request('POST', '/graphs/grants', { path: real, mode: 'open' })
    if (r.status === 404 && wanted()) r = await request('POST', '/graphs/grants', { path: real, mode: 'create' })
    if (!issued(r)) return false
    // The engine resolved the path itself: it must still lead where it did before the request.
    if (!(await same()) || !wanted()) {
      drop(r.body.grant)
      return false
    }
    entry.grant = r.body.grant
    return true
  }

  // True when this file is lost: refused, or not registered in time. A request that
  // failed is tried again at the next start.
  async function restore(handle, entry) {
    const asked = engine
    let timer
    // Not once that engine went away, or the graph was closed or given up below.
    const wanted = () => asked === engine && held.get(handle) === entry
    const limit = new Promise((resolve) => {
      timer = setTimeout(resolve, REGISTER_TIMEOUT_MS, false)
    })
    try {
      if (await Promise.race([regrant(entry, wanted), limit])) return false
    } catch {
      return false
    } finally {
      clearTimeout(timer)
    }
    if (asked !== engine || held.get(handle) !== entry) return false
    held.delete(handle)
    return true
  }

  async function close(handle) {
    const entry = held.get(handle)
    if (!entry) return false
    held.delete(handle)
    if (entry.grant === null) return true
    const r = await revoke(entry.grant)
    return r.status === 204
  }

  return {
    /** The body the engine must see: a handle becomes its current grant. Anything else is left for the engine to refuse. */
    translate(body) {
      if (body === null || typeof body !== 'object') return body
      const sent = { ...body }
      for (const key of GRANT_KEYS) {
        const engineGrant = held.get(sent[key])?.grant
        if (engineGrant) sent[key] = engineGrant
      }
      return sent
    },

    /** The engine exited: its grants are gone with it. */
    forgetGrants() {
      engine++
      for (const entry of held.values()) entry.grant = null
    },

    /** After a restart: registers every held file again and reports those that did not come back. */
    async registerAll() {
      const waiting = [...held].filter(([, entry]) => entry.grant === null)
      // All at once, so files that hang share one time limit instead of adding theirs up.
      const gone = await Promise.all(waiting.map(([handle, entry]) => restore(handle, entry)))
      const lost = waiting.filter((_, i) => gone[i]).map(([handle]) => handle)
      if (lost.length > 0) onLost(lost)
    },

    /** The page was replaced: nobody holds a handle any more. */
    async closeAll() {
      page++
      await Promise.allSettled([...held.keys()].map(close))
    },

    async openGraph() {
      const chosenFor = page
      const result = await showOpen({ title: 'Open a graph', properties: ['openFile'], filters: FILTERS })
      if (result.canceled || !result.filePaths[0]) return { canceled: true }
      return grant(result.filePaths[0], 'open', chosenFor)
    },

    async newGraph() {
      const chosenFor = page
      const result = await showSave({ title: 'Create a graph', defaultPath: 'graph.yaml', filters: FILTERS })
      if (result.canceled || !result.filePath) return { canceled: true }
      let target = result.filePath
      if (!/\.ya?ml$/i.test(path.extname(target))) target += '.yaml'
      return grant(target, 'create', chosenFor)
    },

    recentGraphs() {
      return recents.list()
    },

    async openRecentGraph(id) {
      const filePath = typeof id === 'string' ? recents.pathOf(id) : undefined
      if (!filePath) return { ok: false, code: 'not_found', message: 'that graph is no longer in the list' }
      const result = await grant(filePath, 'open', page)
      if (!result.ok && result.code === 'not_found') recents.remove(id) // the file is gone
      return result
    },

    /** After a first save the new file belongs in the recent list. Only a handle main issued counts. */
    touchRecent(handle) {
      const filePath = held.get(handle)?.file
      if (filePath) recents.add(filePath)
      return Boolean(filePath)
    },

    closeGraph: close,
  }
}

module.exports = { createGraphHandlers, REGISTER_TIMEOUT_MS }
