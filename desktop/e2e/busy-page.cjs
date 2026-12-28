'use strict'
// One leave-with-unsaved-edits scenario in the real app with NO debugger
// attached, for demo.cjs: `electron -r e2e/busy-page.cjs . …`. Chromium gives up
// on a busy page's beforeunload after about half a second, but never while a
// debugger is attached, and Playwright always attaches one. Loaded before
// main.cjs, this stubs the two native dialogs, types into a graph, keeps the
// page busy, asks to leave and writes what happened to the scenario's `out` file.
const { app, dialog, ipcMain, Menu } = require('electron')
const fs = require('node:fs')

// { file, out, leave: 'close' | 'quit' | 'reload', answer, busyMs, afterReportMs?, afterKeyMs? }
// With one of the last two the edit is one real key press and the page is not
// made busy: the leave follows that many milliseconds after the page first
// reports unsaved work, or after the key is sent.
const scenario = JSON.parse(process.env.AP_SCENARIO)
const result = { asked: [], exited: false, pageReplaced: false, text: '' }
let requestedAt = 0

dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [scenario.file] })
dialog.showMessageBox = async (_win, options) => {
  result.asked.push({ message: options.message, afterMs: Date.now() - requestedAt })
  // Cancel after the first question, so a second one cannot loop.
  return { response: result.asked.length === 1 ? scenario.answer : 0 }
}

const report = () => fs.writeFileSync(scenario.out, JSON.stringify(result))
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
app.on('will-quit', () => {
  result.exited = true
  report()
})

async function drive(win) {
  const page = win.webContents
  const run = (code) => page.executeJavaScript(code)
  const appears = (selector) => run(`new Promise((resolve, reject) => {
    const end = Date.now() + 15000
    const look = () => document.querySelector(${JSON.stringify(selector)}) ? resolve(true)
      : Date.now() > end ? reject(new Error('no ' + ${JSON.stringify(selector)})) : setTimeout(look, 50)
    look()
  })`)
  const click = async (testId) => {
    await appears(`[data-testid="${testId}"]`)
    await run(`document.querySelector('[data-testid="${testId}"]').click()`)
  }
  await click('nav-editor')
  await click('editor-open')
  await click('view-split')
  await appears('[data-testid="yaml-content"]')
  // A real click: Chromium asks nothing of a page the person never touched.
  const at = await run(`(() => { const r = document.querySelector('[data-testid="yaml-content"]').getBoundingClientRect(); return { x: r.x + 5, y: r.y + 5 } })()`)
  const mouse = { x: Math.round(at.x), y: Math.round(at.y), button: 'left', clickCount: 1 }
  win.focus()
  page.focus()
  page.sendInputEvent({ type: 'mouseDown', ...mouse })
  page.sendInputEvent({ type: 'mouseUp', ...mouse })
  await sleep(200)
  page.on('did-navigate', () => (result.pageReplaced = true))
  if (scenario.afterReportMs === undefined && scenario.afterKeyMs === undefined) {
    await page.insertText('# typed\n')
    await appears('[data-testid="doc-state"]')
    await sleep(500)
    await run(`void setTimeout(() => { const end = Date.now() + ${Number(scenario.busyMs)}; while (Date.now() < end); }, 0)`)
    await sleep(50)
  } else {
    // Let the graph settle (parsed, validated, drawn), then press one key.
    await sleep(5000)
    const reported = new Promise((resolve) => {
      const hear = (_e, unsaved) => {
        if (!unsaved) return
        ipcMain.off('ap:unsaved', hear)
        resolve()
      }
      ipcMain.on('ap:unsaved', hear)
    })
    for (const type of ['keyDown', 'char', 'keyUp']) page.sendInputEvent({ type, keyCode: 'x' })
    if (scenario.afterReportMs !== undefined) {
      await reported
      await sleep(scenario.afterReportMs)
    } else await sleep(scenario.afterKeyMs)
  }
  requestedAt = Date.now()
  const reloadItem = () => Menu.getApplicationMenu().items.flatMap((i) => i.submenu?.items ?? []).find((i) => i.role === 'reload')
  if (scenario.leave === 'quit') app.quit()
  else if (scenario.leave === 'reload') reloadItem().click(undefined, win, page)
  else win.close()
  await sleep(scenario.busyMs + 2000)
  if (!win.isDestroyed()) result.text = await run(`document.querySelector('[data-testid="yaml-content"]')?.textContent ?? ''`)
  report()
  app.exit(0)
}

app.once('browser-window-created', (_e, win) => {
  win.webContents.once('did-finish-load', () => {
    drive(win).catch((err) => {
      result.error = String(err.message || err)
      report()
      app.exit(1)
    })
  })
})
