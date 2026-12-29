'use strict'
// Why a run's event stream ended with the engine's `error` event. An engine
// that could not store the run makes the stream lost. A resume that started no
// node (`resume_stopped`) left the stored run whole and interrupted, so the
// stream ends like any other (F3.3a).

/** The end reason for the data of an SSE `error` event. */
function streamErrorReason(data) {
  try {
    return JSON.parse(data).code === 'resume_stopped' ? 'end' : 'server_error'
  } catch {
    return 'server_error'
  }
}

module.exports = { streamErrorReason }
