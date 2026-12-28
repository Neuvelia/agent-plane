'use strict'
// Unsaved graph edits survive close, quit and reload (F2.1 requirement 18).
// The renderer cancels the unload while something is unsaved (beforeunload);
// Electron then reports `will-prevent-unload`, and this asks the person what to
// do. The question is asynchronous, so the handler lets the unload stay
// cancelled and repeats the action once there is an answer. A close and a quit
// are one action here: there is one window and closing it quits on every system.
// A hung or crashed renderer never reaches this: its window closes as it would
// without the guard (see `unresponsive`).

/** How long a requested save may take before it counts as not saved. */
const SAVE_TIMEOUT_MS = 30_000
/**
 * Electron silently ignores a reload asked for just after the page cancelled an
 * unload (seen with Electron 45: always within the same turn, sometimes after
 * 0 ms, never after 5 ms), so an answer is acted on a little later.
 */
const ACT_DELAY_MS = 100
/** A permission to reload that was not used by then is dropped. */
const PERMISSION_MS = 1000

const CANCEL = 0
const DISCARD = 1
const SAVE = 2

/** Options of the native question. Cancel is the default and the Escape answer. */
function leaveDialog(action) {
  return {
    type: 'warning',
    buttons: ['Cancel', 'Discard', 'Save'],
    defaultId: CANCEL,
    cancelId: CANCEL,
    noLink: true,
    message: action === 'reload' ? 'Save your changes before reloading?' : 'Save your changes before closing?',
    detail: 'Your graph has changes that are not saved. If you discard them, they are lost.',
  }
}

/**
 * deps.ask(options) shows the dialog and resolves { response }. deps.requestSave(id)
 * asks the renderer to save; it answers through answerSave. deps.close() asks
 * to close the window (the renderer is consulted again), deps.destroy() closes
 * it without consulting the renderer, deps.reload() reloads the page.
 */
function createLeaveGuard(deps) {
  let closing = false
  let phase = null // 'asking' | 'saving'
  let permission = null // set while one reload may discard the draft
  let save = null // { id, action, timer }
  let lastId = 0
  let page = 0

  function forbidReload() {
    clearTimeout(permission)
    permission = null
  }

  function endSave() {
    clearTimeout(save?.timer)
    save = null
    phase = null
  }

  async function ask(action) {
    phase = 'asking'
    const asked = page
    let choice = CANCEL
    try {
      choice = (await deps.ask(leaveDialog(action))).response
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

  function requestSave(action) {
    phase = 'saving'
    const id = ++lastId
    save = { id, action, timer: setTimeout(endSave, SAVE_TIMEOUT_MS) }
    try {
      deps.requestSave(id)
    } catch {
      endSave()
    }
  }

  return {
    /** The window was asked to close, directly or by a quit. */
    closeRequested() {
      closing = true
      forbidReload()
    },
    /** `will-prevent-unload`: preventDefault() here lets the page unload after all. */
    preventUnload(event) {
      const action = closing ? 'close' : 'reload'
      closing = false
      if (permission) {
        forbidReload()
        event.preventDefault()
      } else if (!phase) void ask(action)
    },
    /** The renderer's answer to requestSave. Anything not asked for, or late, does nothing. */
    answerSave(id, ok) {
      if (!save || save.id !== id) return
      const { action } = save
      endSave()
      if (ok !== true) return
      if (action === 'close') deps.close()
      else deps.reload()
    },
    /**
     * The window stopped answering. Chromium closes such a window itself after
     * a second, except while a debugger (DevTools) is attached: then a close
     * that the page never answered would leave it open for good.
     */
    unresponsive() {
      if (closing) deps.destroy()
    },
    /** The page is gone (navigation or crash): questions, saves and permissions about it end. */
    pageGone() {
      page++
      closing = false
      forbidReload()
      endSave()
    },
  }
}

module.exports = { createLeaveGuard, leaveDialog, ACT_DELAY_MS, PERMISSION_MS, SAVE_TIMEOUT_MS }
