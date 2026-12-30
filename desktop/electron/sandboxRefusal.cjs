'use strict'
// A packaged app refuses to start when the environment asks for no sandbox
// (ADR-0098). Electron reads this variable on its own, whatever its value, and
// no launcher of a package is in a position to see that, so main checks it
// before it opens a window or starts the engine.
const VARIABLE = 'ELECTRON_DISABLE_SANDBOX'

const MESSAGE = 'Tarmind does not start without the Chromium sandbox'
const DETAIL = `The environment variable ${VARIABLE} asks for no sandbox, and a packaged Tarmind refuses to start then. Remove the variable and start Tarmind again.`

// A person who names the switch at this start has asked for it. What follows
// `--` is not a switch.
function personAsksForNoSandbox(argv) {
  const end = argv.indexOf('--')
  return (end < 0 ? argv : argv.slice(0, end)).includes('--no-sandbox')
}

/**
 * True means this process must do nothing else: it shows why and exits with
 * code 1. The dialog waits for `ready`, before which Linux only prints it, and
 * does not block, so a second start is still answered.
 * deps: { app, dialog, env, argv, log }.
 */
function refuseNoSandboxEnvironment({ app, dialog, env, argv, log }) {
  if (!app.isPackaged || !(VARIABLE in env) || personAsksForNoSandbox(argv)) return false
  log(`${MESSAGE}. ${DETAIL}`)
  void app
    .whenReady()
    .then(() => dialog.showMessageBox({ type: 'error', message: MESSAGE, detail: DETAIL }))
    .catch(() => {}) // the reason is in the log already, and the exit is what counts
    .finally(() => app.exit(1))
  return true
}

module.exports = { refuseNoSandboxEnvironment }
