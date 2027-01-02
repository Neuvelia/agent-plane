'use strict'
const { app, BrowserWindow, dialog, ipcMain, nativeTheme, shell } = require('electron')
const { claimSingleInstance } = require('./singleInstance.cjs')

// First of all: a second start on this user-data directory must not read or
// write a settings file, ask the login shell, start an engine or show anything
// (F2.5 requirement 10). Keep this above everything else in this file.
if (!claimSingleInstance({ app, dialog, windows: () => BrowserWindow.getAllWindows(), platform: process.platform })) return

// REL1 requirement 8 (#389): on Linux and Windows Chromium's spellchecker downloads
// Hunspell dictionaries from redirector.gvt1.com for its languages. Every session
// there gets no spellchecker and no languages (disabling alone still downloads);
// macOS keeps the system spellchecker, which downloads nothing.
if (process.platform !== 'darwin') {
  app.on('session-created', (created) => {
    created.setSpellCheckerEnabled(false)
    created.setSpellCheckerLanguages([])
  })
}

// Before any window and any engine (ADR-0098). It stays below the spellchecker
// rule, which a refused start needs too: it reaches `ready` to show its error.
const { refuseNoSandboxEnvironment } = require('./sandboxRefusal.cjs')
if (refuseNoSandboxEnvironment({ app, dialog, env: process.env, argv: process.argv, log: console.error })) return

const { spawn } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { isAllowed, isBodyAllowed, startsRun } = require('./allowlist.cjs')
const { createEngineState, limitAnnounce, stopChild } = require('./engineState.cjs')
const { createGraphHandlers } = require('./graphs.cjs')
const { createRecents } = require('./recents.cjs')
const { createRepositories } = require('./repositories.cjs')
const { createRecordingSettings } = require('./recording.cjs')
const { createArtifactReader } = require('./artifacts.cjs')
const { createRunExporter } = require('./runExport.cjs')
const { createBillingLinks } = require('./billing.cjs')
const { streamErrorReason } = require('./streamEnd.cjs')
const { createLeaveGuard, revealWindow } = require('./leaveGuard.cjs')
const { ICON_FILES, windowIcon } = require('./appIcon.cjs')
const { readCatalogue } = require('./agents.cjs')
const { applyChange, createAgentSettings } = require('./agentSettings.cjs')
const { connectDialog, CONFIRM } = require('./findAgent.cjs')
const { activeRuns, agentEnvNames, createRestartGate, sidecarPlan, startWithFallback } = require('./agentSidecar.cjs')
const { createLoginShell } = require('./loginShell.cjs')
const { applyMaxConcurrency, createExecutionSettings } = require('./execution.cjs')
const { checkSidecarVersion, locateSidecar } = require('./sidecar.cjs')

// The sidecar is the Go engine. The renderer is only a client of its API. A
// packaged app runs only the engine in its own resources (REL1 requirement 6);
// TARMIND_BIN and the repository's bin/ apply to a checkout only.
const repoRoot = path.resolve(__dirname, '..', '..')
const sidecarBinary = locateSidecar({
  packaged: app.isPackaged,
  resourcesPath: process.resourcesPath,
  platform: process.platform,
  repoRoot,
  env: process.env,
  exists: fs.existsSync,
})
const binary = sidecarBinary.path
const storeDir = process.env.TARMIND_STORE_DIR || path.join(app.getPath('userData'), 'runs')

let sidecar = null
let api = null // { base, token } - kept in this process only
let ready = null
const streams = new Map() // subId -> { controller, sender }
// Running, starting or stopped, told to the renderer on every change (F2.5 requirement 11).
const engineState = createEngineState({
  publish: (state) => {
    for (const win of BrowserWindow.getAllWindows()) if (!win.isDestroyed()) win.webContents.send('ap:engine', state)
  },
})
// Recording is fixed per sidecar process (ADR-0023): a changed preference
// applies when the app next starts the sidecar, never to a running one.
const recordingSettings = createRecordingSettings(path.join(app.getPath('userData'), 'recording.json'))
let session = { recording: false, diffs: false, shellLogs: false, resumable: false, missing: [] }
// Agent adapters (F2.14, ADR-0060, ADR-0062): agents.json holds the chosen
// binaries and extra names; values stay in this process and the sidecar.
// Names main's environment lacks are asked of the login shell (ADR-0080).
const loginShell = createLoginShell({ platform: process.platform, env: process.env })
const agentSettings = createAgentSettings(path.join(app.getPath('userData'), 'agents.json'), {
  env: process.env,
  loginShell,
  pickBinary: () => dialog.showOpenDialog(BrowserWindow.getFocusedWindow() ?? undefined, { title: 'Choose the agent CLI', properties: ['openFile'] }),
  platform: process.platform,
  confirmConnect: async (display, file) => (await dialog.showMessageBox(BrowserWindow.getFocusedWindow() ?? undefined, connectDialog(display, file))).response === CONFIRM,
})
// Default max concurrency (F2.5i, ADR-0064 amendment): execution.json holds the
// value; it is bounded by this computer's logical cores and read at each start.
const executionSettings = createExecutionSettings(path.join(app.getPath('userData'), 'execution.json'), { os })

// One sidecar process for a plan: its flags and explicit environment. Rejects
// with `exitCode` when serve exits before its announcement line.
function startSidecar(plan) {
  return new Promise((resolve, reject) => {
    // Argument values (binary paths) and the environment are never logged.
    const child = spawn(binary, ['serve', '--store-dir', storeDir, ...plan.args], { stdio: ['pipe', 'pipe', 'pipe'], env: plan.env })
    sidecar = child
    engineState.spawned(child)
    let buffer = ''
    let settled = false
    let liftLimit = () => {}
    const fail = (err) => {
      if (!settled) {
        settled = true
        liftLimit()
        reject(err)
      }
    }
    liftLimit = limitAnnounce(engineState, child, fail)
    const remedy = app.isPackaged ? 'Install the app again.' : 'Run "make build" first.'
    child.on('error', (err) => fail(new Error(`cannot start ${binary}: ${err.message}. ${remedy}`)))
    child.on('exit', (code) => {
      if (sidecar === child) {
        api = null
        repositories.forgetGrants() // nothing is ready once the engine is gone
        graphs.forgetGrants()
      }
      engineState.exited(child)
      fail(Object.assign(new Error(`tarmind serve exited with code ${code}`), { exitCode: code }))
    })
    child.stderr.on('data', () => {}) // never forwarded: it may contain graph output
    child.stdout.on('data', (chunk) => {
      buffer += chunk.toString('utf8')
      const newline = buffer.indexOf('\n')
      if (newline < 0 || settled) return
      try {
        const info = JSON.parse(buffer.slice(0, newline))
        api = { base: `http://127.0.0.1:${info.port}`, token: info.token }
        settled = true
        liftLimit()
        resolve()
      } catch (err) {
        fail(err)
      }
    })
  })
}

// Reads the adapter table from the sidecar binary, then starts serve with the
// agent configuration; a configuration serve refuses (exit 2) is dropped row by
// row and marked invalid (F2.14 Failure behavior).
async function launch() {
  if (sidecarBinary.error) throw new Error(sidecarBinary.error)
  // A packaged app refuses an engine of another version (REL1 requirement 7).
  const mismatch = app.isPackaged ? await checkSidecarVersion(binary, app.getVersion()) : null
  if (mismatch) throw new Error(mismatch)
  const catalogue = await readCatalogue(binary)
  agentSettings.setCatalogue(catalogue)
  const recording = recordingSettings.load()
  const config = agentSettings.config()
  const concurrency = executionSettings.startFlag()
  const names = agentEnvNames(catalogue, config, process.env)
  await loginShell.resolve(names)
  const login = loginShell.valuesFor(names)
  const planFor = (exclude) => sidecarPlan({ catalogue, config, env: process.env, recording, exclude, concurrency: concurrency.args, login, platform: process.platform })
  const { plan, invalid } = await startWithFallback(planFor, startSidecar)
  session = plan.recording
  agentSettings.started(invalid, config)
  executionSettings.started(concurrency)
}

function stopSidecar() {
  for (const s of streams.values()) s.controller.abort()
  return stopChild(sidecar)
}

// Settles when the last restart is over, so a request naming a graph waits for
// its file to be registered again.
let restored = Promise.resolve()

// "running" is said only once the repositories and open graphs are registered
// again, so what the renderer reads then is the new engine's answer.
function restartSidecar() {
  const restart = engineState.start(async () => {
    await stopSidecar()
    graphs.forgetGrants() // also drops a grant the old engine answered just before it exited
    ready = launch()
    await ready
    await repositories.registerAll()
    await graphs.registerAll()
  })
  restored = restart.catch(() => {})
  return restart
}

// The renderer's request as the engine must see it (ADR-0021: it names a graph by handle).
async function forward(method, requestPath, body) {
  await restored
  return request(method, requestPath, graphs.translate(body))
}

// The restart gate: a restart and a run start never interleave (F2.14 requirement 3).
const restartGate = createRestartGate({
  activeRuns: () => activeRuns(request, () => api !== null),
  restart: restartSidecar,
})

async function request(method, requestPath, body) {
  // A failed restart leaves `ready` rejected; its message names the binary, so it is not passed on.
  await ready.catch(() => {})
  if (!api) throw new Error('the tarmind sidecar is not running')
  const response = await fetch(api.base + requestPath, {
    method,
    headers: { Authorization: `Bearer ${api.token}`, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await response.text()
  let json = null
  try {
    json = text ? JSON.parse(text) : null
  } catch {
    json = null
  }
  return { status: response.status, body: json }
}

// Server-sent events are parsed here (fetch, because EventSource cannot send an
// Authorization header). Each event is forwarded as the decoded JSON object.
async function stream(sender, subId, runId) {
  const controller = new AbortController()
  streams.set(subId, { controller, sender })
  const end = (reason) => {
    streams.delete(subId)
    if (!sender.isDestroyed()) sender.send('ap:end', subId, reason)
  }
  try {
    await ready.catch(() => {})
    if (!api) return end('closed') // no engine; the launch error names the binary and stays here
    const response = await fetch(`${api.base}/runs/${encodeURIComponent(runId)}/events`, {
      headers: { Authorization: `Bearer ${api.token}` },
      signal: controller.signal,
    })
    if (!response.ok || !response.body) return end(`http ${response.status}`)
    const decoder = new TextDecoder()
    let buffer = ''
    for await (const chunk of response.body) {
      buffer += decoder.decode(chunk, { stream: true })
      let split
      while ((split = buffer.indexOf('\n\n')) >= 0) {
        const message = buffer.slice(0, split)
        buffer = buffer.slice(split + 2)
        const name = /^event: (.*)$/m.exec(message)?.[1]
        const data = /^data: (.*)$/m.exec(message)?.[1]
        if (name === 'event' && data && !sender.isDestroyed()) sender.send('ap:event', subId, JSON.parse(data))
        if (name === 'end') return end('end')
        // A resume that started no node ends the stream like a finished one: the run is interrupted (F3.3a).
        if (name === 'error') return end(streamErrorReason(data))
      }
    }
    end('closed')
  } catch (err) {
    end(controller.signal.aborted ? 'aborted' : String(err.message || err))
  }
}

ipcMain.handle('ap:request', (_e, method, requestPath, body) => {
  // Only the exact documented routes are reachable from the renderer (ADR-0021);
  // /graphs/grants and every other route stay main-only.
  if (!isAllowed(method, requestPath)) {
    return { status: 400, body: { error: { code: 'bad_request', message: 'path not allowed' } } }
  }
  if (!isBodyAllowed(method, requestPath, body)) {
    return { status: 400, body: { error: { code: 'bad_request', message: 'body not allowed' } } }
  }
  // A run start or resume goes through the restart gate so a restart cannot cancel it (ADR-0060 decision 6).
  if (startsRun(method, requestPath)) return restartGate.startRun(() => forward(method, requestPath, body))
  return forward(method, requestPath, body)
})

// Graph files are chosen here, in native dialogs, and reach the renderer only as
// opaque handles (ADR-0021). The dialog functions are looked up at call time so
// an end-to-end test can stub them.
const graphs = createGraphHandlers({
  request: (method, requestPath, body) => request(method, requestPath, body),
  showOpen: (options) => dialog.showOpenDialog(BrowserWindow.getFocusedWindow() ?? undefined, options),
  showSave: (options) => dialog.showSaveDialog(BrowserWindow.getFocusedWindow() ?? undefined, options),
  recents: createRecents(path.join(app.getPath('userData'), 'recent-graphs.json')),
  restarted: () => restored,
  // Sent before "running", so a page never takes a lost graph for a restored one.
  onLost: (handles) => {
    for (const win of BrowserWindow.getAllWindows()) if (!win.isDestroyed()) win.webContents.send('ap:graphsLost', handles)
  },
})
ipcMain.handle('ap:openGraph', () => graphs.openGraph())
ipcMain.handle('ap:newGraph', () => graphs.newGraph())
ipcMain.handle('ap:recentGraphs', () => graphs.recentGraphs())
ipcMain.handle('ap:openRecentGraph', (_e, id) => graphs.openRecentGraph(id))
ipcMain.handle('ap:touchRecent', (_e, grant) => graphs.touchRecent(grant))
ipcMain.handle('ap:closeGraph', (_e, grant) => graphs.closeGraph(grant))
// The repository list (F2.13, ADR-0063). The folder comes from the native dialog
// or from repositories.json, never from the renderer: no handler below takes a
// path, entries are addressed by id, and /repositories/grants stays main-only.
const repositories = createRepositories(path.join(app.getPath('userData'), 'repositories.json'), {
  request: (method, requestPath, body) => request(method, requestPath, body),
  pickFolder: () => dialog.showOpenDialog(BrowserWindow.getFocusedWindow() ?? undefined, { title: 'Add a repository', properties: ['openDirectory'] }),
})
ipcMain.handle('ap:repositories', () => repositories.list())
ipcMain.handle('ap:addRepository', () => repositories.add())
ipcMain.handle('ap:removeRepository', (_e, id) => repositories.remove(id))
ipcMain.handle('ap:recheckRepositories', () => repositories.recheck())
// The renderer reads and changes only the preference; it learns whether this
// session records and which configured names are unset, never their values.
const recordingView = (settings) => ({ ...settings, active: session.recording, diffsActive: session.diffs, shellLogsActive: session.shellLogs, resumableActive: session.resumable, resumableSupported: process.platform !== 'win32', missing: [...session.missing] })
ipcMain.handle('ap:recordingSettings', () => recordingView(recordingSettings.load()))
ipcMain.handle('ap:setRecordingSettings', (_e, input) => {
  const result = recordingSettings.save(input)
  return result.ok ? { ok: true, settings: recordingView(result.settings) } : result
})
// A stored artifact (F3.5, ADR-0074): the renderer names a run and an artifact
// id only; main validates both, sends its own Range and returns at most 1 MiB as text.
const artifacts = createArtifactReader({
  endpoint: async () => {
    await ready
    return api
  },
  fetch: (url, init) => fetch(url, init),
})
ipcMain.handle('ap:readArtifact', (_e, runId, artifactId) => artifacts.read(runId, artifactId))
// Run export (F3.7c, ADR-0100): the renderer names a run and a format; main reads
// the bytes, asks for the file and writes it. The dialog is looked up at call
// time so an end-to-end test can stub it.
const runExporter = createRunExporter({
  endpoint: async () => {
    await ready
    return api
  },
  fetch: (url, init) => fetch(url, init),
  showSave: (options) => dialog.showSaveDialog(BrowserWindow.getFocusedWindow() ?? undefined, options),
  storeDir,
})
ipcMain.handle('ap:exportRun', (_e, runId, format) => runExporter.save(runId, format))

// Provider billing pages (F3.10b, ADR-0108): an ID in, a fixed address to the system browser.
const billing = createBillingLinks({ openExternal: (address) => shell.openExternal(address) })
ipcMain.handle('ap:openBillingPage', (_e, provider) => billing.open(provider))
// Settings, Agents (F2.14): ids, names and booleans cross the bridge; a binary
// path only enters from a native dialog (chosen, or found on PATH and confirmed,
// ADR-0088) and no environment value leaves main.
// A saved change restarts the sidecar at once when no run is active, else it
// applies after restart (ADR-0060 decision 6).
// While the engine is stopped a saved setting is only saved: the next start uses it, and only the
// person's Restart engine starts one (F2.5 requirement 11).
const settingsGate = { requestRestart: async () => (engineState.state() === 'stopped' ? { ok: false, reason: 'stopped' } : restartGate.requestRestart()) }
const applyAgentChange = (result) => applyChange(agentSettings, settingsGate, result)
ipcMain.handle('ap:agentSettings', () => agentSettings.view())
ipcMain.handle('ap:chooseAgentBinary', async (_e, id) => applyAgentChange(await agentSettings.chooseBinary(id)))
ipcMain.handle('ap:connectFoundAgent', async (_e, id) => applyAgentChange(await agentSettings.connectFound(id)))
ipcMain.handle('ap:clearAgentBinary', (_e, id) => applyAgentChange(agentSettings.clearBinary(id)))
ipcMain.handle('ap:setAgentModel', (_e, id, model) => applyAgentChange(agentSettings.setModel(id, model)))
ipcMain.handle('ap:setAgentExtraNames', (_e, id, names) => applyAgentChange(agentSettings.setExtraNames(id, names)))
// Settings, Execution (F2.5i): a number crosses the bridge, main validates it
// against the core bound and applies it through the same restart gate.
ipcMain.handle('ap:executionSettings', () => executionSettings.view())
// With no engine nothing "is in use", so a save never reports a restart that did not happen.
const concurrencyStore = { ...executionSettings, inUse: () => api !== null && executionSettings.inUse() }
ipcMain.handle('ap:setMaxConcurrency', (_e, value) => applyMaxConcurrency(concurrencyStore, settingsGate, value))
ipcMain.handle('ap:engineState', () => engineState.report())
ipcMain.handle('ap:restartEngine', async () => ({ ...(await restartGate.requestRestart()), settings: agentSettings.view() }))
ipcMain.on('ap:subscribe', (e, subId, runId) => void stream(e.sender, subId, String(runId)))
ipcMain.on('ap:unsubscribe', (_e, subId) => streams.get(subId)?.controller.abort())

// Unsaved graph edits (F2.1 requirement 18): the guard of the one window. Only
// its own renderer may answer, and only a save main asked for.
let leaveGuard = null
let guardedContents = null
ipcMain.on('ap:savedBeforeLeave', (e, id, ok) => {
  if (e.sender === guardedContents) leaveGuard.answerSave(id, ok)
})
ipcMain.on('ap:unsaved', (e, value) => {
  if (e.sender === guardedContents) leaveGuard.setUnsaved(value)
})

function guardUnsaved(win) {
  const contents = win.webContents
  const alive = (act) => () => {
    if (!win.isDestroyed()) act()
  }
  guardedContents = contents
  leaveGuard = createLeaveGuard({
    asking: () => contents.send('ap:leaveAsked'),
    ask: (options) => {
      revealWindow(win)
      return dialog.showMessageBox(win, options)
    },
    requestSave: (id) => contents.send('ap:saveBeforeLeave', id),
    close: alive(() => win.close()),
    destroy: alive(() => win.destroy()),
    reload: alive(() => contents.reload()),
    // Stopping inside `did-start-navigation` crashes Electron 45.
    stop: () => setImmediate(alive(() => contents.stop())),
  })
  const guard = leaveGuard
  win.on('close', (event) => guard.closeRequested(event))
  contents.on('will-prevent-unload', (event) => guard.preventUnload(event))
  // A blocked link starts a navigation too, so only one to the shown page counts.
  contents.on('did-start-navigation', (_e, url, inPlace, isMainFrame) => {
    if (isMainFrame && !inPlace && url === contents.getURL()) guard.reloadStarted()
  })
  contents.on('did-stop-loading', () => guard.loadStopped())
  contents.on('did-navigate', () => guard.pageGone())
  contents.on('render-process-gone', () => guard.pageGone())
}

// macOS hides the window buttons in full screen, and no CSS query tells the page:
// say it on every change, and again after a load or reload (F2.5j, ADR-0105).
function reportFullScreen(win) {
  const report = () => win.webContents.send('ap:fullScreen', win.isFullScreen())
  win.on('enter-full-screen', report)
  win.on('leave-full-screen', report)
  win.webContents.on('did-finish-load', report)
}

function createWindow() {
  const winIcon = windowIcon(process.platform)
  const win = new BrowserWindow({
    width: 1440,
    height: 900,
    // The window paints before the renderer: match the system appearance, the
    // renderer's default theme (F2.5b), so a light system shows no black flash.
    backgroundColor: nativeTheme.shouldUseDarkColors ? '#000000' : '#FFFFFF',
    title: 'Tarmind',
    // Linux and Windows window/taskbar icon; ignored on macOS (see app.dock below).
    ...(winIcon ? { icon: winIcon } : {}),
    // macOS: hide the native title bar so the window is black edge to edge. The
    // renderer's global bar becomes the drag area (class "mac" in styles.css).
    // The three buttons are 60px wide on macOS 26: at x 14 they sit in the middle of the
    // 88px rail of a collapsed side menu (--rail-width in styles.css).
    ...(process.platform === 'darwin' ? { titleBarStyle: 'hidden', trafficLightPosition: { x: 14, y: 16 } } : {}),
    webPreferences: {
      preload: path.join(__dirname, 'preload.cjs'),
      // The sandboxed preload cannot call app.getVersion(); it reads this one
      // argument and exposes it as a read-only string (F2.11 requirement 7).
      additionalArguments: [`--tarmind-app-version=${app.getVersion()}`],
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      webSecurity: true,
    },
  })
  if (process.platform === 'darwin') reportFullScreen(win)
  guardUnsaved(win)
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  win.webContents.on('will-navigate', (event) => event.preventDefault())
  // A reload drops the renderer's subscriptions without telling us; stop their
  // streams so they do not keep following runs for a page that no longer exists.
  // Only once the page is replaced: a navigation can be blocked or stopped.
  win.webContents.on('did-navigate', () => {
    for (const [id, s] of streams) if (s.sender === win.webContents) s.controller.abort()
    void graphs.closeAll()
  })
  win.loadFile(path.join(__dirname, '..', 'dist', 'index.html'))
  return win
}

// Asynchronous on purpose: while showErrorBox or a ...Sync dialog is open this
// process cannot answer a second start, which after about 20 s kills it.
async function reportEngineFailure(win, err) {
  const options = { type: 'error', message: 'Tarmind engine unavailable', detail: String(err.message || err) }
  if (!win?.isDestroyed()) await dialog.showMessageBox(win, options)
  app.quit()
}

app.whenReady().then(() => {
  // The sidecar's repository grants die with its process: register the stored list again.
  restartGate
    .firstStart(() =>
      engineState.start(async () => {
        ready = launch()
        await ready
        await repositories.registerAll()
      }),
    )
    .catch(() => {})
  // macOS shows the Dock icon from the app bundle; running from source needs it set.
  if (process.platform === 'darwin' && app.dock && !app.isPackaged) app.dock.setIcon(ICON_FILES.png)
  // Attached first: if createWindow threw, the failure would still be shown and end the app.
  let win
  ready.catch((err) => reportEngineFailure(win, err))
  win = createWindow()
})
app.on('window-all-closed', () => app.quit())
// Only here is leaving certain: `before-quit` also runs for a quit the person
// then cancels, and the engine must keep running for them.
app.on('will-quit', () => {
  engineState.close()
  for (const s of streams.values()) s.controller.abort()
  // Closing stdin makes `tarmind serve` cancel active runs and exit.
  sidecar?.stdin?.end()
  setTimeout(() => sidecar?.kill(), 1500).unref()
})
