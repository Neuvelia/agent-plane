'use strict'
// Whether the engine process (`agentplane serve`) is there (F2.5 requirement
// 10, #506). Main is the only one who knows: it sees the child exit. The
// renderer is told one word, running, starting or stopped, and nothing about
// the exit, the binary or the environment.

/**
 * deps.publish(state) sends a changed state to the renderer.
 *
 * A start (the first one or a restart) decides the state by how it ends, so the
 * exit of the engine being replaced, or of one `serve` refused during the
 * fallback, never shows as "stopped". Outside a start only the exit of the
 * current child counts.
 */
function createEngineState({ publish }) {
  let state = 'starting'
  let current = null
  let starting = false
  let started = false
  let closed = false

  function set(next) {
    if (closed || next === state) return
    state = next
    publish(next)
  }

  return {
    state: () => state,
    /** A child was spawned: it is the engine from now on. */
    spawned(child) {
      current = child
    },
    exited(child) {
      if (child !== current) return
      current = null
      if (!starting) set('stopped')
    },
    /**
     * Runs one start. A failed first start says nothing: main shows its error
     * box and quits. A failed restart is "stopped".
     */
    async start(run) {
      const first = !started
      started = true
      starting = true
      set('starting')
      try {
        await run()
        set(current ? 'running' : 'stopped')
      } catch (err) {
        if (!first) set('stopped')
        throw err
      } finally {
        starting = false
      }
    },
    /** The app is quitting: the engine's exit is not news. */
    close() {
      closed = true
    },
  }
}

/**
 * Ends one engine process: closing stdin makes `serve` cancel its runs and
 * exit, and a forced kill is the bounded fallback. A child that never started
 * (no pid) emits no `exit`, so it is not waited for.
 */
function stopChild(child, timeoutMs = 1500) {
  if (!child || child.pid === undefined || child.exitCode !== null || child.signalCode !== null) return Promise.resolve()
  return new Promise((resolve) => {
    child.once('exit', () => resolve())
    child.stdin?.end()
    setTimeout(() => child.kill(), timeoutMs).unref()
  })
}

module.exports = { createEngineState, stopChild }
