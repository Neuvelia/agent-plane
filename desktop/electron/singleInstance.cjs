'use strict'
// One app per user-data directory (F2.5 requirement 10, #507). Two apps on one
// directory overwrite each other's settings files: each keeps them in memory
// and writes them back whole. Electron's lock is keyed by that directory, so
// apps with different directories still run side by side.
//
// app.exit, not app.quit: before `ready`, quit() lets the rest of main run and
// `ready` still fires, so the second process would read settings and start an
// engine. The caller must also return at once.

/**
 * Takes the lock. False means another app holds it: this process is exiting
 * with code 0 and must do nothing else. Otherwise every later start brings this
 * app's window forward. What that start passed (arguments, working directory)
 * is untrusted and ignored.
 * deps: { app, windows (BrowserWindow.getAllWindows), platform }.
 */
function claimSingleInstance({ app, windows, platform }) {
  if (!app.requestSingleInstanceLock()) {
    app.exit(0)
    return false
  }
  app.on('second-instance', () => bringForward({ app, windows, platform }))
  return true
}

// No window yet or no longer: nothing to show. Opening or closing one here is
// not this module's job.
function bringForward({ app, windows, platform }) {
  const win = windows().find((w) => !w.isDestroyed())
  if (!win) return
  if (win.isMinimized()) win.restore()
  win.show()
  win.focus()
  // macOS: focusing a window does not activate an app that is in the background.
  if (platform === 'darwin') app.focus({ steal: true })
}

module.exports = { claimSingleInstance }
