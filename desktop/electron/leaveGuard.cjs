'use strict'
// Unsaved graph edits survive close, quit and reload (F2.1 requirement 18).
// The page reports one bit, "something is unsaved". While it is set, main stops
// the window's `close` and asks at once: a busy or hung page cannot be asked,
// because Chromium gives up on `beforeunload` after about half a second and
// leaves anyway. A reload has no such hook, so a navigation to the same page
// that starts while the bit is set is stopped. `beforeunload`
// (`will-prevent-unload`) is the backstop for an edit whose bit has not arrived.
// A close and a quit are one action here: there is one window and closing it
// quits on every system. The question is asynchronous, so leaving is stopped
// first and repeated once there is an answer.

/** How long a requested save may take before the person is told and asked again. */
const SAVE_TIMEOUT_MS = 5000
/**
 * Electron silently ignores a reload asked for just after the page cancelled an
 * unload (seen with Electron 45: always within the same turn, sometimes after
 * 0 ms, never after 5 ms), so an answer is acted on a little later.
 */
const ACT_DELAY_MS = 100
/**
 * A permission to reload that was not used by then is dropped. A busy page
 * takes the reload only once it is free, so this is not short.
 */
const PERMISSION_MS = 10_000

const CANCEL = 0
const DISCARD = 1
const SAVE = 2

/**
 * Options of the native question. Cancel is the default and the Escape answer.
 * `late` is the question asked when a save has not answered.
 */
function leaveDialog(action, late = false) {
  const before = action === 'reload' ? 'Save your changes before reloading?' : 'Save your changes before closing?'
  return {
    type: 'warning',
    buttons: ['Cancel', 'Discard', 'Save'],
    defaultId: CANCEL,
    cancelId: CANCEL,
    noLink: true,
    message: late ? 'Your changes are not saved yet.' : before,
    detail: late
      ? 'Saving has not finished. You can try to save again, or discard your changes.'
      : 'Your graph has changes that are not saved. If you discard them, they are lost.',
  }
}

/**
 * Brings a minimised or hidden window back, so a question attached to it is
 * seen. It never throws: a window that cannot be shown must still be asked
 * about, or the app could not be quit.
 */
function revealWindow(win) {
  try {
    if (win.isDestroyed()) return
    if (win.isMinimized()) win.restore()
    win.show()
  } catch {
    // the question is asked anyway
  }
}

/**
 * deps.ask(options) shows the dialog and resolves { response }. deps.asking()
 * tells the page a question is about to open. deps.requestSave(id) asks the page
 * to save; it answers through answerSave. deps.close() asks to close the window
 * (checked again), deps.destroy() closes it without consulting anything,
 * deps.reload() reloads the page and deps.stop() stops a navigation.
 */
function createLeaveGuard(deps) {
  let unsaved = false
  let closing = false
  let phase = null // 'asking' | 'saving'
  let save = null // { id, timer }
  let lastId = 0
  let page = 0
  let permission = null // set while a reload may discard the draft
  let navigating = false // the page is being replaced: nothing left to ask
  let stopped = false // a stopped reload's `will-prevent-unload` is still due

  function forbidReload() {
    clearTimeout(permission)
    permission = null
  }

  function endSave() {
    clearTimeout(save?.timer)
    save = null
    phase = null
  }

  async function ask(action, late) {
    phase = 'asking'
    const asked = page
    let choice = CANCEL
    try {
      deps.asking()
      choice = (await deps.ask(leaveDialog(action, late))).response
    } catch {
      // no dialog, no leaving
    }
    await new Promise((resolve) => setTimeout(resolve, ACT_DELAY_MS))
    if (asked !== page) return
    phase = null
    if (choice === SAVE) requestSave(action)
    else if (choice !== DISCARD) return
    else if (action === 'close') deps.destroy()
    else {
      permission = setTimeout(forbidReload, PERMISSION_MS)
      deps.reload()
    }
  }

  /** Someone wants to leave with unsaved changes. A dialog already open is its own sign. */
  function attempt(action) {
    const late = phase === 'saving'
    if (late) endSave()
    if (!phase) void ask(action, late)
  }

  function requestSave(action) {
    phase = 'saving'
    const id = ++lastId
    const timer = setTimeout(() => attempt(action), SAVE_TIMEOUT_MS)
    save = { id, action, timer }
    try {
      deps.requestSave(id)
    } catch {
      endSave()
    }
  }

  return {
    /** The page's report: something typed or edited is not in the file. */
    setUnsaved(value) {
      unsaved = value === true
      // A clean page no longer holds an unload, so the event a stopped reload
      // still owed may never come; it must not swallow a later one.
      if (!unsaved) stopped = false
    },
    /** The window's `close`, directly or by a quit. */
    closeRequested(event) {
      forbidReload()
      if (!unsaved) {
        closing = true
        return
      }
      event.preventDefault()
      attempt('close')
    },
    /** `will-prevent-unload`: preventDefault() here lets the page unload after all. */
    preventUnload(event) {
      const action = closing ? 'close' : 'reload'
      closing = false
      if (permission) event.preventDefault()
      else if (stopped) stopped = false
      else if (!navigating) attempt(action)
    },
    /** A navigation of the window to the page it shows: a reload. */
    reloadStarted() {
      if (!unsaved || permission) {
        navigating = true
        return
      }
      stopped = true
      deps.stop()
      attempt('reload')
    },
    /** Loading ended, whether or not the page was replaced. */
    loadStopped() {
      navigating = false
    },
    /** The answer to requestSave. Anything not asked for, or late, does nothing. */
    answerSave(id, ok) {
      if (!save || save.id !== id) return
      const { action } = save
      endSave()
      if (ok !== true) return
      if (action === 'close') deps.close()
      else deps.reload()
    },
    /** The page is gone (replaced or crashed): all that was about it ends. */
    pageGone() {
      page++
      unsaved = false
      closing = false
      navigating = false
      stopped = false
      forbidReload()
      endSave()
    },
  }
}

module.exports = { createLeaveGuard, leaveDialog, revealWindow, ACT_DELAY_MS, PERMISSION_MS, SAVE_TIMEOUT_MS }
