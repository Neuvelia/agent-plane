'use strict'
// Save one run as export format v1 (F3.7c, ADR-0100). The renderer passes a run
// id and a format, nothing else. Main reads the document with its own token,
// asks for the file in a native save dialog and writes the engine's bytes there
// itself: a temporary file with mode 0600, then a rename, as `runs export
// --output` does. Like the command it refuses a file inside the run store. No
// path crosses the bridge: a save answers with the file's base name.
const crypto = require('node:crypto')
const fs = require('node:fs')
const path = require('node:path')
const { ID } = require('./allowlist.cjs')

const RUN_ID = new RegExp(`^${ID}$`)
const MAX_RUN_ID = 128
const FILTERS = { json: { name: 'JSON', extensions: ['json'] }, csv: { name: 'CSV', extensions: ['csv'] } }

const failed = (code, message) => ({ ok: false, code, message })

const validRequest = (runId, format) =>
  typeof runId === 'string' && runId.length <= MAX_RUN_ID && RUN_ID.test(runId) && typeof format === 'string' && Object.hasOwn(FILTERS, format)

/** The document, or the engine's refusal in its own words (the error envelope carries no path). */
async function read(endpoint, fetch, runId, format) {
  const api = await endpoint().catch(() => null)
  if (!api) return failed('unavailable', 'The engine is not running.')
  try {
    const response = await fetch(`${api.base}/runs/${runId}/export?format=${format}`, {
      headers: { Authorization: `Bearer ${api.token}` },
    })
    if (response.status === 200) return { ok: true, bytes: new Uint8Array(await response.arrayBuffer()) }
    const error = await response.json().then(
      (body) => body?.error,
      () => undefined,
    )
    return failed(error?.code ?? 'unavailable', error?.message ?? `The engine refused the export (${response.status}).`)
  } catch {
    return failed('unavailable', 'The engine did not answer.')
  }
}

const identity = (file) => fs.promises.stat(file, { bigint: true }).catch(() => null)

/** True when file or one of its parents is the directory dir, by identity and not by path text. */
async function inside(file, dir) {
  const store = await identity(dir)
  if (!store) return false
  for (let at = file; ; at = path.dirname(at)) {
    const info = await identity(at)
    if (info && info.dev === store.dev && info.ino === store.ino) return true
    if (path.dirname(at) === at) return false
  }
}

/** The chosen file in its real directory: symlinks are resolved before the store check and the write. */
async function resolveTarget(chosen) {
  const dir = path.dirname(chosen)
  const real = await fs.promises.realpath(dir).catch(() => dir) // a missing directory: the write reports it
  return path.join(real, path.basename(chosen))
}

/** Writes through a temporary file, so a failure leaves neither a partial file nor a stray temporary. */
async function writeAtomic(file, bytes) {
  const temporary = path.join(path.dirname(file), `.tarmind-export-${crypto.randomBytes(8).toString('hex')}.tmp`)
  const handle = await fs.promises.open(temporary, 'wx', 0o600)
  try {
    try {
      await handle.writeFile(bytes)
      await handle.sync()
    } finally {
      await handle.close()
    }
    await fs.promises.rename(temporary, file)
  } catch (err) {
    await fs.promises.rm(temporary, { force: true })
    throw err
  }
}

/**
 * createRunExporter returns `save(runId, format)`. `endpoint()` resolves to the
 * sidecar's `{ base, token }` or null; `showSave(options)` is the native dialog;
 * `storeDir` is the run store of the sidecar.
 */
function createRunExporter({ endpoint, fetch, showSave, storeDir }) {
  return {
    async save(runId, format) {
      if (!validRequest(runId, format)) return failed('invalid', 'This run cannot be exported.')
      // Read first: a refused export opens no dialog.
      const doc = await read(endpoint, fetch, runId, format)
      if (!doc.ok) return doc
      const answer = await showSave({ title: 'Export run', defaultPath: `run-${runId}.${format}`, filters: [FILTERS[format]] })
      if (answer.canceled || !answer.filePath) return { ok: false, canceled: true }
      const target = await resolveTarget(answer.filePath)
      if (await inside(target, storeDir)) return failed('inside_store', 'Choose a place outside the run store.')
      try {
        await writeAtomic(target, doc.bytes)
      } catch (err) {
        // The system's message holds the path; only its code is passed on.
        return failed('write_failed', `The file could not be written (${err?.code ?? 'unknown error'}).`)
      }
      return { ok: true, name: path.basename(target) }
    },
  }
}

module.exports = { createRunExporter }
