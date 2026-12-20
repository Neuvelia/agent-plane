'use strict'
// Artifact read for the renderer (F3.5 requirement 8, ADR-0074). The generic
// `ap:request` bridge cannot read a log: it always sends JSON, passes no Range
// and parses the body as JSON. This reader takes only a run id and an artifact
// id, validates both, builds the route and the Range header itself and returns
// at most the first MiB as text. No path, header or range ever comes from the
// renderer, and the bytes are only decoded here, never interpreted.
const { ID } = require('./allowlist.cjs')

const RUN_ID = new RegExp(`^${ID}$`)
const ARTIFACT_ID = /^sha256-[0-9a-f]{64}$/
const MAX_RUN_ID = 128
/** The preview the inspector shows: the first MiB, requested with a Range. */
const PREVIEW_BYTES = 1024 * 1024
/** An error body is a small JSON envelope; anything longer is not read. */
const ERROR_BYTES = 4096

const validIds = (runId, artifactId) =>
  typeof runId === 'string' && runId.length <= MAX_RUN_ID && RUN_ID.test(runId) && typeof artifactId === 'string' && ARTIFACT_ID.test(artifactId)

/** Reads at most `limit` bytes of a response body, then stops the transfer. */
async function readBounded(response, limit, controller) {
  const parts = []
  let total = 0
  let more = false
  if (response.body) {
    for await (const chunk of response.body) {
      const bytes = chunk instanceof Uint8Array ? chunk : new Uint8Array(chunk)
      parts.push(bytes.subarray(0, Math.max(0, limit - total)))
      total += bytes.length
      if (total >= limit) {
        more = total > limit
        break
      }
    }
  }
  controller.abort()
  const out = new Uint8Array(Math.min(total, limit))
  let at = 0
  for (const p of parts) {
    out.set(p, at)
    at += p.length
  }
  return { bytes: out, more }
}

/** The whole artifact size: from Content-Range on a 206, else what was received. */
function sizeOf(response, received, more) {
  const range = /^bytes \d+-\d+\/(\d+)$/.exec(response.headers.get('content-range') ?? '')
  if (range) return Number(range[1])
  const length = Number(response.headers.get('content-length'))
  if (Number.isSafeInteger(length) && length >= received) return length
  return more ? received + 1 : received
}

async function readPreview(response, controller) {
  const { bytes, more } = await readBounded(response, PREVIEW_BYTES, controller)
  const sizeBytes = sizeOf(response, bytes.length, more)
  const truncated = sizeBytes > bytes.length
  // A cut preview may end inside a UTF-8 sequence: stream mode holds that tail
  // back instead of showing a replacement character for it.
  const text = new TextDecoder('utf-8').decode(bytes, { stream: truncated })
  return { state: 'available', status: response.status, text, shownBytes: bytes.length, sizeBytes, truncated }
}

/** 404 and 409 carry the artifact state (missing, corrupt); a 404 without one is an id the run never announced. */
async function readRefusal(response, controller) {
  const { bytes } = await readBounded(response, ERROR_BYTES, controller)
  let state
  try {
    state = JSON.parse(new TextDecoder().decode(bytes)).state
  } catch {
    state = undefined
  }
  if (response.status === 404) return { state: state === 'missing' ? 'missing' : 'unknown', status: 404 }
  return { state: state === 'corrupt' ? 'corrupt' : 'unavailable', status: response.status }
}

/**
 * createArtifactReader returns `read(runId, artifactId)`. `endpoint()` resolves
 * to the sidecar's `{ base, token }` or null; `fetch` is injected for tests.
 */
function createArtifactReader({ endpoint, fetch }) {
  return {
    async read(runId, artifactId) {
      if (!validIds(runId, artifactId)) return { state: 'invalid', status: 0 }
      const api = await endpoint().catch(() => null)
      if (!api) return { state: 'unavailable', status: 0 }
      const controller = new AbortController()
      try {
        const response = await fetch(`${api.base}/runs/${runId}/artifacts/${artifactId}`, {
          headers: { Authorization: `Bearer ${api.token}`, Range: `bytes=0-${PREVIEW_BYTES - 1}` },
          signal: controller.signal,
        })
        if (response.status === 200 || response.status === 206) return await readPreview(response, controller)
        if (response.status === 404 || response.status === 409) return await readRefusal(response, controller)
        controller.abort()
        return { state: 'unavailable', status: response.status }
      } catch {
        controller.abort()
        return { state: 'unavailable', status: 0 }
      }
    },
  }
}

module.exports = { createArtifactReader, PREVIEW_BYTES }
