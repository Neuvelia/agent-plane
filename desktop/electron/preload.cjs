'use strict'
// The renderer gets a narrow, promise-based surface. It never sees the sidecar
// port or token, and has no filesystem, process or network access of its own.
const { contextBridge, ipcRenderer } = require('electron')

// The desktop app version (Electron app.getVersion(), passed by main as one
// argument). Shown beside the engine version; no compatibility check is made.
const VERSION_ARG = '--tarmind-app-version='
const appVersion = (process.argv.find((a) => a.startsWith(VERSION_ARG)) ?? '').slice(VERSION_ARG.length).slice(0, 64)

let nextSub = 0
const subs = new Map()

ipcRenderer.on('ap:event', (_e, subId, event) => subs.get(subId)?.onEvent(event))
ipcRenderer.on('ap:end', (_e, subId, reason) => {
  subs.get(subId)?.onEnd(reason)
  subs.delete(subId)
})

// Saving before the window closes or reloads (F2.1 requirement 18): main says
// when it asks the person, asks for the save, and only a yes or no goes back.
let saveBeforeLeave = null
let leaveAsked = null
ipcRenderer.on('ap:leaveAsked', () => leaveAsked?.())
ipcRenderer.on('ap:saveBeforeLeave', (_e, id) => {
  Promise.resolve(saveBeforeLeave ? saveBeforeLeave() : false).then(
    (ok) => ipcRenderer.send('ap:savedBeforeLeave', id, ok === true),
    () => ipcRenderer.send('ap:savedBeforeLeave', id, false),
  )
})

contextBridge.exposeInMainWorld('tarmind', {
  setUnsaved: (value) => ipcRenderer.send('ap:unsaved', value === true),
  onSaveBeforeLeave: (handler, asked) => {
    saveBeforeLeave = handler
    leaveAsked = asked
    return () => {
      if (saveBeforeLeave !== handler) return
      saveBeforeLeave = null
      leaveAsked = null
    }
  },
  appVersion,
  request: (method, path, body) => ipcRenderer.invoke('ap:request', method, path, body),
  subscribe: (runId, onEvent, onEnd) => {
    const subId = ++nextSub
    subs.set(subId, { onEvent, onEnd })
    ipcRenderer.send('ap:subscribe', subId, runId)
    return () => {
      subs.delete(subId)
      ipcRenderer.send('ap:unsubscribe', subId)
    }
  },
  // Graph files for the editor and New run: native dialogs run in the main
  // process and the renderer receives only an opaque grant and a file name, never a path.
  openGraph: () => ipcRenderer.invoke('ap:openGraph'),
  newGraph: () => ipcRenderer.invoke('ap:newGraph'),
  recentGraphs: () => ipcRenderer.invoke('ap:recentGraphs'),
  openRecentGraph: (id) => ipcRenderer.invoke('ap:openRecentGraph', id),
  touchRecent: (grant) => ipcRenderer.invoke('ap:touchRecent', grant),
  closeGraph: (grant) => ipcRenderer.invoke('ap:closeGraph', grant),
  // Open graphs whose file the restarted engine did not take back (#505): their handles.
  onGraphsLost: (listener) => {
    const handler = (_e, grants) => listener(grants)
    ipcRenderer.on('ap:graphsLost', handler)
    return () => ipcRenderer.removeListener('ap:graphsLost', handler)
  },
  // Repository list (F2.13): the folder dialog runs in main and entries are addressed
  // by id. No method here takes a path; the renderer only reads each root as display text.
  repositories: () => ipcRenderer.invoke('ap:repositories'),
  addRepository: () => ipcRenderer.invoke('ap:addRepository'),
  removeRepository: (id) => ipcRenderer.invoke('ap:removeRepository', id),
  recheckRepositories: () => ipcRenderer.invoke('ap:recheckRepositories'),
  // "Record run values" (ADR-0023): a preference held by the main process that
  // takes effect when the engine next starts. No environment values pass here.
  recordingSettings: () => ipcRenderer.invoke('ap:recordingSettings'),
  setRecordingSettings: (settings) => ipcRenderer.invoke('ap:setRecordingSettings', settings),
  // A stored artifact (F3.5): ids only; main builds the route and the Range and
  // returns at most the first MiB as text with its state.
  readArtifact: (runId, artifactId) => ipcRenderer.invoke('ap:readArtifact', runId, artifactId),
  // Save one run as export format v1 (F3.7c): main reads it, opens the save
  // dialog and writes the file; no path or token passes here.
  exportRun: (runId, format) => ipcRenderer.invoke('ap:exportRun', runId, format),
  // Open a provider's billing page in the system browser (F3.10b): an ID only;
  // main holds the addresses.
  openBillingPage: (provider) => ipcRenderer.invoke('ap:openBillingPage', provider),
  // Settings, Agents (F2.14): rows are addressed by adapter id. The binary is
  // chosen in main's native dialog; no method takes or returns a path or an
  // environment value, only base names, names and set/not-set flags.
  // connectFoundAgent: main finds the program on PATH and asks the person to confirm it.
  agentSettings: () => ipcRenderer.invoke('ap:agentSettings'),
  chooseAgentBinary: (id) => ipcRenderer.invoke('ap:chooseAgentBinary', id),
  connectFoundAgent: (id) => ipcRenderer.invoke('ap:connectFoundAgent', id),
  clearAgentBinary: (id) => ipcRenderer.invoke('ap:clearAgentBinary', id),
  setAgentModel: (id, model) => ipcRenderer.invoke('ap:setAgentModel', id, model),
  setAgentExtraNames: (id, names) => ipcRenderer.invoke('ap:setAgentExtraNames', id, names),
  restartEngine: () => ipcRenderer.invoke('ap:restartEngine'),
  // Whether the engine is there (F2.5 requirement 11): 'running', 'starting' or 'stopped' ('recovering' as
  // an answer only), nothing else.
  engineState: () => ipcRenderer.invoke('ap:engineState'),
  onEngineState: (listener) => {
    const forward = (_e, state) => listener(state)
    ipcRenderer.on('ap:engine', forward)
    return () => ipcRenderer.removeListener('ap:engine', forward)
  },
  // macOS only (F2.5j): whether the window is in full screen, where it has no window buttons.
  onFullScreen: (listener) => {
    const forward = (_e, full) => listener(full === true)
    ipcRenderer.on('ap:fullScreen', forward)
    return () => ipcRenderer.removeListener('ap:fullScreen', forward)
  },
  // Settings, Execution (F2.5i): the default max concurrency, a number only;
  // main validates it against the core bound and keeps the file.
  executionSettings: () => ipcRenderer.invoke('ap:executionSettings'),
  setMaxConcurrency: (value) => ipcRenderer.invoke('ap:setMaxConcurrency', value),
})
