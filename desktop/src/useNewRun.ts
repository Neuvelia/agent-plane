import { useEngineChanges, useGraphsLost } from './engine'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { startRun, validateGraph } from './api'
import { getCapabilities } from './capabilities'
import { editDocument, openDocument, recentGraphs, saveDocument } from './editor/api'
import type { NewRunPorts } from './newRunPorts'
import { NewRunSession } from './newRunSession'
import type { ChosenGraph } from './types'

// F2.5e: binds a NewRunSession to the component's lifetime and to the bridge.

// The bridge is read on each call, so rendering without one (server markup in tests) is safe.
const bridgePorts = (): NewRunPorts => ({
  openGraph: () => window.tarmind.openGraph(),
  openRecentGraph: (id) => window.tarmind.openRecentGraph(id),
  recentGraphs,
  closeGraph: (grant) => window.tarmind.closeGraph(grant),
  validate: validateGraph,
  document: async (grant) => {
    const r = await openDocument(grant)
    return r.ok ? { text: r.doc.text, hash: r.doc.hash, definition: r.doc.definition ?? null, ...(r.doc.version ? { version: r.doc.version } : {}) } : null
  },
  repositories: async () => (await window.tarmind.repositories()).items,
  edit: editDocument,
  save: saveDocument,
  start: startRun,
  capabilities: getCapabilities,
  // async: a bridge without the call (an older main) is a failed read, not a throw.
  agentSettings: async () => window.tarmind.agentSettings(),
})

/** The window's focus events, as attachSession uses them. */
export interface FocusSource {
  addEventListener(type: 'focus', listener: () => void): void
  removeEventListener(type: 'focus', listener: () => void): void
}

/**
 * Binds a session to one mount of the screen and returns the cleanup. StrictMode
 * unmounts and remounts synchronously, so the session is disposed (its grant
 * released) only when no mount is left once the current task ends. Coming back
 * to the window (for example after saving the file elsewhere) checks the graph again.
 */
export function attachSession(session: Pick<NewRunSession, 'start' | 'recheck' | 'dispose'>, target: FocusSource, mounts: { current: number }): () => void {
  mounts.current += 1
  session.start()
  const recheck = () => session.recheck()
  target.addEventListener('focus', recheck)
  return () => {
    mounts.current -= 1
    target.removeEventListener('focus', recheck)
    queueMicrotask(() => {
      if (mounts.current === 0) session.dispose()
    })
  }
}

export function useNewRun(initialGraph: ChosenGraph | undefined, onStarted: (runId: string) => void) {
  const [session] = useState(() => new NewRunSession(bridgePorts(), initialGraph))
  const state = useSyncExternalStore(session.subscribe, session.snapshot, session.snapshot)
  const mounts = useRef(0)
  useEffect(() => attachSession(session, window, mounts), [session])
  useGraphsLost((grants) => session.lost(grants))
  useEngineChanges((state) => (state === 'running' ? session.reconnect() : session.stopped()))
  return {
    ...state,
    setValue: (name: string, value: string) => session.setValue(name, value),
    stepConcurrency: (delta: 1 | -1) => session.stepConcurrency(delta),
    chooseFile: () => void session.chooseFile(),
    chooseRecent: (r: Parameters<NewRunSession['chooseRecent']>[0]) => void session.chooseRecent(r),
    pickRepository: (node: string, root: string) => session.pickRepository(node, root),
    cancelPending: () => session.cancelPending(),
    savePending: () => void session.savePending(),
    recheck: () => session.recheck(),
    review: () => session.review(),
    back: () => session.back(),
    run: () => void session.run(onStarted),
  }
}
