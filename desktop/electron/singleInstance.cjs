'use strict'
// One app per user-data directory (F2.5 requirement 10, #507). Two apps on one
// directory overwrite each other's settings files: each keeps them in memory
// and writes them back whole. Electron's lock is keyed by that directory, so
// apps with different directories still run side by side.
//
// app.exit, not app.quit: before `ready`, quit() lets the rest of main run and
// `ready` still fires, so the second process would read settings and start an
// engine. The caller must also return at once.
//
// requestSingleInstanceLock() also answers false when the lock cannot be made
// (user-data or temp directory not writable, disk full), and exiting then would
// leave an app that never opens and says nothing. On Linux the two are told
// apart by Chromium's own lock, a link `SingletonLock` -> `<host>-<pid>` in the
// user-data directory. Elsewhere false always means "held".
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

// Why the lock link cannot be read when there is certainly no lock: there is
// none, it is not a link (Chromium makes nothing else) or the directory is a file.
const NO_LOCK = new Set(['ENOENT', 'EINVAL', 'ENOTDIR'])
// This person may not look into the directory, so who holds it cannot be told.
const NO_ACCESS = new Set(['EACCES', 'EPERM'])

/** After a refused claim: 'free' only when no running app holds the lock, 'unreadable' or 'held' otherwise. */
function lockState(userData, { readlink, hostname, pid, kill }) {
  let target
  try {
    target = readlink(path.join(userData, 'SingletonLock'))
  } catch (err) {
    if (NO_ACCESS.has(err.code)) return 'unreadable'
    return NO_LOCK.has(err.code) ? 'free' : 'held'
  }
  const [, host, owner] = /^(.*)-([1-9]\d*)$/.exec(target) ?? []
  if (host !== hostname()) return 'held' // does not parse, or another computer's
  if (Number(owner) === pid) return 'free'
  try {
    kill(Number(owner), 0)
    return 'held'
  } catch (err) {
    return err.code === 'ESRCH' ? 'free' : 'held'
  }
}

// Ends this process with an error on screen. Before `ready` Linux only prints
// it, so it waits; blocking is harmless in a process that holds no lock.
function refuseUnreadable({ app, dialog }, userData) {
  void app.whenReady().then(() => {
    dialog.showErrorBox('AgentPlane cannot open its data folder', `Your account has no access to this folder:\n${userData}\n\nAnother account may own it, for example after the app was started with sudo. Fix its permissions and start the app again.`)
    app.exit(1)
  })
}

const SYSTEM = { readlink: fs.readlinkSync, hostname: os.hostname, pid: process.pid, kill: (pid, signal) => process.kill(pid, signal) }

/**
 * Takes the lock. False means this process must do nothing else: it is exiting
 * with code 0 because another app holds the directory, or showing an error and
 * exiting with code 1 because the directory cannot be looked into. True means
 * go on; every later start then brings this app's window forward. What that
 * start passed (arguments, working directory) is untrusted and ignored. When
 * the lock cannot be made and nobody holds it, the app goes on without one, as
 * it did before #507.
 * deps: { app, dialog, windows (BrowserWindow.getAllWindows), platform, system? }.
 */
function claimSingleInstance({ app, dialog, windows, platform, system = SYSTEM }) {
  const state = () => (platform === 'linux' ? lockState(app.getPath('userData'), system) : 'held')
  let claimed = app.requestSingleInstanceLock()
  // Asked again when free: the holder may just have quit.
  if (!claimed && state() === 'free') claimed = app.requestSingleInstanceLock()
  const refused = claimed ? 'free' : state()
  if (refused === 'unreadable') {
    refuseUnreadable({ app, dialog }, app.getPath('userData'))
    return false
  }
  if (refused === 'held') {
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
