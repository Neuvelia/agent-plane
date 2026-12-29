import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { en } from '../i18n/en'
import { bridgeMessage, useEngineChanges, useGraphsLost } from '../engine'
import type { GraphGrantResult, RecentGraph } from '../types'
import { useI18n } from '../i18n'
import type { Op, OpenResponse, OpResult } from './types'
import { createOpQueue, type OpQueue } from './opQueue'
import { createSaveQueue } from './saveQueue'
import { analyzed, edited, fromNew, fromOpen, isDirty, newGraphText, redo as redoDoc, reloaded, runBlock, saved, type as typeDoc, undo as undoDoc, validating, validationFailed, withConflict, type DocState } from './doc'
import { editDocument, openDocument, runGrant, recentGraphs, saveDocument, statDocument, validateText } from './api'

/** How long typing pauses before the text is validated (spec F2.1, requirement 12). */
export const VALIDATE_DELAY_MS = 300

export type EditorError = { kind: 'open' | 'save' | 'edit' | 'run'; message: string }

/** `kept`: no verdict on the operation (dropped, or it could not be asked), so what was typed stays. */
export type ApplyResult = { ok: true; results: OpResult[] } | { ok: false; message: string; kept?: boolean }

/** Something the person asked for that would leave unsaved changes behind. */
export interface Leave {
  run: () => Promise<void>
}

/** A preview's answer. `refused` tells the engine's verdict on the operations from a request that got none. */
export type PreviewResult = { ok: true; doc: OpenResponse } | { ok: false; refused: boolean; message: string }

/** The saved file a run was asked for: its permissions are shown, and only this version may start. */
export interface RunReady {
  grant: string
  /** Hash of the file's bytes. */
  hash: string
  /** The engine's semantic version of that text. */
  version: string
}

export interface GraphDocument {
  doc: DocState | null
  busy: 'opening' | 'saving' | 'starting' | null
  error: EditorError | null
  recent: RecentGraph[]
  /** A restarted engine did not take this graph's file back, so it cannot be saved (#505). */
  disconnected: boolean
  /** Something typed is in a field and not in the draft. */
  typed: boolean
  leave: Leave | null
  open: () => void
  /**
   * New graph through the native save dialog; `draft` builds the text from the chosen file name (a template, F2.12),
   * default blank. `fill` edits the new draft once, before any save (F2.13 requirement 11: a chosen repository).
   */
  create: (draft?: (label: string) => string | null, fill?: Op[]) => void
  openRecent: (id: string) => void
  close: () => void
  type: (text: string) => void
  /**
   * Sends operations; a success replaces the draft as one undo step. One made before an earlier one is
   * answered waits for it when it can (opQueue.ts), else it is dropped if the text changed meanwhile.
   */
  applyOps: (ops: Op[], opts?: { quiet?: boolean }) => Promise<ApplyResult>
  /**
   * Asks the engine what operations would produce, without adopting the answer:
   * the draft, history and file are unchanged (port-edit previews, binding checks).
   */
  previewOps: (ops: Op[], opts?: { typed?: boolean }) => Promise<PreviewResult>
  /** Validate the draft now instead of after the typing pause. */
  revalidate: () => void
  undo: () => void
  redo: () => void
  save: () => Promise<void>
  /** Save and run, first half: saves a changed draft. Returns the saved file, or null when it cannot be run; starts nothing. */
  prepareRun: () => Promise<RunReady | null>
  /** Save and run, second half: starts a run of exactly that file. Returns the run id, or null when nothing started. */
  startRun: (ready: RunReady, inputs: string[]) => Promise<string | null>
  keepMine: () => Promise<void>
  /** Reads the file again in place of the draft; false when it could not be read, which is then said. */
  reload: () => Promise<boolean>
  /**
   * Reads the file again for the run panel and never drops unsaved changes: with those, another version on disk
   * becomes the conflict banner. True when the draft is the file as read. An answer no longer `wanted` changes nothing.
   */
  reread: (wanted: () => boolean) => Promise<boolean>
  /** Looks at the file on disk: a clean draft follows it, one with unsaved changes gets the conflict banner. */
  checkFile: () => Promise<void>
  dismissError: () => void
  /** Leave prompt answers. */
  saveAndLeave: () => Promise<void>
  discardAndLeave: () => Promise<void>
  cancelLeave: () => void
}

export interface GraphDocumentOptions {
  /** A save asked for on the way out did not happen: the app stays open and shows the editor. */
  onSaveRefused?: () => void
}

/** Controls holding a change that is not in the document yet (an uncommitted field, an unconfirmed edit). */
const UNSAVED_INPUT = '[data-unsaved]'
/** Fields of a new entry (a port, a graph input, a map row): unsaved while they hold text. */
const NEW_ENTRY = '[data-entry]'

const holdsInput = (): boolean =>
  document.querySelector(UNSAVED_INPUT) !== null || [...document.querySelectorAll<HTMLInputElement>(NEW_ENTRY)].some((e) => e.value.trim() !== '')

/** Joins calls for the same grant while the first one has no answer. */
function createOnce<T>() {
  let pending: { grant: string; answer: Promise<T | null> } | null = null
  return (grant: string, ask: () => Promise<T | null>): Promise<T | null> => {
    if (pending?.grant === grant) return pending.answer
    const mine = { grant, answer: ask().finally(() => pending === mine && (pending = null)) }
    pending = mine
    return mine.answer
  }
}

// The editor's document lives above the screen, so it survives navigating to
// another screen and back. The file is the truth: this hook holds text and asks
// the sidecar what it means.
export function useGraphDocument({ onSaveRefused }: GraphDocumentOptions = {}): GraphDocument {
  const { t } = useI18n()
  const [doc, setDocState] = useState<DocState | null>(null)
  const [busy, setBusy] = useState<GraphDocument['busy']>(null)
  const [error, setError] = useState<EditorError | null>(null)
  const [recent, setRecent] = useState<RecentGraph[]>([])
  const [leave, setLeave] = useState<Leave | null>(null)
  // The document as of the last change, not as of the last render: what leaving
  // with unsaved work is decided by. Only `setDoc` writes it.
  const docRef = useRef(doc)
  const validateSeq = useRef(0)
  const [tick, setTick] = useState(0)
  // The grant that did not come back after a restart. A graph opened later has another.
  const [cutGrant, setCutGrant] = useState<string | null>(null)
  // The same, for a commit that happens before the next render.
  const cutRef = useRef<string | null>(null)
  // Something typed is in a field and not in the draft (the DOM marks, see holdsInput).
  const [typed, setTyped] = useState(false)
  // Requests the engine has not answered yet (with the grant they are about), how
  // many of them change the draft, and the changes that were refused or dropped.
  // `reason` is set when the engine's words belong in the error line, not beside a field.
  const inFlight = useRef(new Map<Promise<unknown>, string>())
  const writing = useRef(0)
  const refused = useRef<{ grant: string; reason?: string }[]>([])
  const [saves] = useState(createSaveQueue)
  /** The graph whose save still waits for changes on their way. */
  const [waitingGrant, setWaitingGrant] = useState<string | null>(null)
  /** The edits of one grant: a graph opened later does not wait for those of the last one. */
  const queueRef = useRef<{ grant: string; queue: OpQueue } | null>(null)
  /** Counts changes of the draft that are not edits (typing, undo, redo, reload): a waiting edit gives way to them. */
  const rewrites = useRef(0)
  const errorRef = useRef(error)
  errorRef.current = error
  /** How many were `refused` when main started asking the person about leaving. */
  const askedAt = useRef<number | null>(null)
  const track = useCallback(<T,>(grant: string, request: Promise<T>): Promise<T> => {
    const tracked: Promise<T> = request.finally(() => inFlight.current.delete(tracked))
    inFlight.current.set(tracked, grant)
    return tracked
  }, [])

  // Leaving with unsaved work (electron/leaveGuard.cjs): main is told one bit as
  // soon as it changes, and `beforeunload` holds the page while it is set, for
  // the moment before main has heard.
  const isUnsaved = useCallback(() => {
    const current = docRef.current
    return (current !== null && isDirty(current)) || writing.current > 0 || holdsInput()
  }, [])
  const hold = useCallback(
    (e: BeforeUnloadEvent) => {
      if (!isUnsaved()) return
      askedAt.current ??= refused.current.length
      e.preventDefault()
      e.returnValue = ''
    },
    [isUnsaved],
  )
  const reported = useRef<boolean | null>(null)
  const report = useCallback(() => {
    // Only the cut-off banner reads this. Never from inside the event: React would render
    // before the field's own onChange and put the old value back.
    if (cutRef.current !== null) setTimeout(() => setTyped(holdsInput()), 0)
    const now = isUnsaved()
    if (now === reported.current) return
    reported.current = now
    if (now) window.addEventListener('beforeunload', hold)
    else window.removeEventListener('beforeunload', hold)
    window.tarmind?.setUnsaved?.(now)
  }, [hold, isUnsaved])
  const setDoc = useCallback(
    (change: DocState | null | ((current: DocState | null) => DocState | null)) => {
      docRef.current = typeof change === 'function' ? change(docRef.current) : change
      // Told before the render, which can take long on a large graph.
      report()
      setDocState(docRef.current)
    },
    [report],
  )
  /**
   * A change to the draft that the engine is working on: unsaved until the
   * returned function is called, which is after the answer is in the document.
   */
  const beginWrite = useCallback(() => {
    writing.current++
    report()
    return () => {
      writing.current--
      report()
    }
  }, [report])
  useLayoutEffect(() => report())
  useEffect(() => {
    // Fields change their marks and texts without rendering this hook.
    const later = () => void setTimeout(report, 0)
    const now = () => report()
    const marks = new MutationObserver(now)
    marks.observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['data-unsaved'] })
    document.addEventListener('input', now, true)
    document.addEventListener('reset', later, true)
    return () => {
      marks.disconnect()
      document.removeEventListener('input', now, true)
      document.removeEventListener('reset', later, true)
      window.removeEventListener('beforeunload', hold)
    }
  }, [hold, report])
  const [rendered, setRendered] = useState<{ done: () => void } | null>(null)
  useEffect(() => rendered?.done(), [rendered])
  /** Resolves once the state updates queued so far are on screen (and in docRef). */
  const afterRender = useCallback(() => new Promise<void>((done) => setRendered({ done })), [])

  const refreshRecent = useCallback(() => void recentGraphs().then(setRecent), [])
  useEffect(refreshRecent, [refreshRecent])

  const closeGrant = (grant: string) => void window.tarmind.closeGraph(grant).catch(() => undefined)

  // Every action the person asks for ends here if the bridge rejects: nothing fails in silence.
  const attemptAction = useCallback((action: () => Promise<void>) => action().catch((e) => setError({ kind: 'open', message: bridgeMessage(e) })), [])

  // F2.13: the edits that fill a new template draft, applied as one edit of the
  // text just created. A refusal keeps the F2.12 draft and is reported; text the
  // person typed meanwhile wins, as for any operation.
  const fillNew = useCallback(async (grant: string, text: string, fill: Op[]) => {
    if (fill.length === 0) return
    const written = beginWrite()
    try {
      const r = await track(grant, editDocument(grant, text, fill))
      if (!r.ok) {
        const message = r.detail?.suggestion ? `${r.detail.message} (${r.detail.suggestion})` : r.message
        refused.current.push({ grant, reason: message })
        setError({ kind: 'edit', message })
        return
      }
      setDoc((d) => (d && d.grant === grant && d.draft === text ? edited(d, r.doc) : d))
    } finally {
      written()
    }
  }, [beginWrite, setDoc, track])

  // Replace the open document with a freshly chosen one; the old grant is revoked
  // only once the new one is in place.
  const adopt = useCallback(
    async (result: GraphGrantResult, kind: 'open' | 'new', draft: (label: string) => string | null = newGraphText, fill: Op[] = []) => {
      if ('canceled' in result) return
      if (!result.ok) {
        setError({ kind: 'open', message: result.message })
        return
      }
      const previous = docRef.current
      if (kind === 'new') {
        const text = draft(result.label)
        if (text === null) {
          closeGrant(result.grant)
          setError({ kind: 'open', message: 'the template is unavailable' })
          return
        }
        setDoc(fromNew(result.grant, result.label, text))
        void fillNew(result.grant, text, fill)
      } else {
        setBusy('opening')
        const opened = await openDocument(result.grant).finally(() => setBusy(null))
        if (!opened.ok) {
          closeGrant(result.grant)
          setError({ kind: 'open', message: opened.message })
          return
        }
        setDoc(fromOpen(result.grant, opened.doc))
      }
      setError(null)
      if (previous) closeGrant(previous.grant)
      refreshRecent()
    },
    [refreshRecent, fillNew, setDoc],
  )

  // Anything that would drop unsaved text asks first.
  const guarded = useCallback((action: () => Promise<void>) => {
    const current = docRef.current
    if (current && isUnsaved()) setLeave({ run: action })
    else void attemptAction(action)
  }, [attemptAction, isUnsaved])

  const open = useCallback(() => guarded(async () => adopt(await window.tarmind.openGraph(), 'open')), [adopt, guarded])
  const create = useCallback((draft?: (label: string) => string | null, fill?: Op[]) => guarded(async () => adopt(await window.tarmind.newGraph(), 'new', draft, fill)), [adopt, guarded])
  const openRecent = useCallback((id: string) => guarded(async () => adopt(await window.tarmind.openRecentGraph(id), 'open')), [adopt, guarded])
  const close = useCallback(
    () =>
      guarded(async () => {
        const current = docRef.current
        if (current) closeGrant(current.grant)
        setDoc(null)
        setError(null)
      }),
    [guarded, setDoc],
  )

  /** A change of the draft that is not an edit. */
  const rewrite = useCallback((change: (d: DocState) => DocState) => {
    const before = docRef.current?.draft
    setDoc((d) => (d ? change(d) : d))
    if (docRef.current?.draft !== before) rewrites.current++
  }, [setDoc])
  const type = useCallback((text: string) => rewrite((d) => typeDoc(d, text, Date.now())), [rewrite])
  /** One edit whose turn has come: asks the engine about the draft as it is now. */
  const sendOps = useCallback(async (asked: { grant: string; rewrites: number; error: EditorError | null; giveUp: boolean }, ops: Op[], quiet = false): Promise<ApplyResult> => {
    /** No verdict on the operation: what was typed stays. */
    const drop = (message: string, reason?: string): ApplyResult => {
      refused.current.push({ grant: asked.grant, reason })
      return { ok: false, message, kept: true }
    }
    const changed = 'the text changed while the operation ran'
    const current = docRef.current
    if (current?.grant !== asked.grant || rewrites.current !== asked.rewrites || asked.giveUp) return drop(changed)
    // No request: no engine knows this grant, so no verdict can come (#505).
    if (current.grant === cutRef.current) {
      if (!quiet) setError({ kind: 'edit', message: en['editor.cut.field'] })
      return drop(en['editor.cut.field'], quiet ? undefined : en['editor.cut.field'])
    }
    const text = current.draft
    const r = await editDocument(current.grant, text, ops)
    if (!r.ok) {
      const message = r.detail?.suggestion ? `${r.detail.message} (${r.detail.suggestion})` : r.message
      refused.current.push({ grant: asked.grant, reason: quiet ? undefined : message })
      if (!quiet && docRef.current?.grant === asked.grant) setError({ kind: 'edit', message })
      // Only a refused operation carries a detail; anything else is no verdict on what was typed.
      return { ok: false, message, kept: r.detail === undefined }
    }
    // The person kept typing while the engine worked: their text wins.
    if (docRef.current?.grant !== asked.grant || docRef.current.draft !== text) return drop(changed)
    // An error that an earlier edit left after this one was made has not been read yet.
    setError((e) => (e === asked.error ? null : e))
    setDoc((d) => (d ? edited(d, r.doc) : d))
    return { ok: true, results: r.doc.results ?? [] }
  }, [setDoc])
  const applyOps = useCallback(async (ops: Op[], opts?: { quiet?: boolean }): Promise<ApplyResult> => {
    const grant = docRef.current?.grant
    if (grant === undefined) return { ok: false, message: 'no graph is open' }
    if (queueRef.current?.grant !== grant) queueRef.current = { grant, queue: createOpQueue() }
    const asked = { grant, rewrites: rewrites.current, error: errorRef.current }
    const written = beginWrite()
    try {
      return await track(grant, queueRef.current.queue.run(ops, (giveUp) => sendOps({ ...asked, giveUp }, ops, opts?.quiet)))
    } finally {
      written()
    }
  }, [beginWrite, sendOps, track])
  const previewOps = useCallback(async (ops: Op[], opts?: { typed?: boolean }): Promise<PreviewResult> => {
    const current = docRef.current
    if (!current) return { ok: false, refused: false, message: 'no graph is open' }
    if (current.grant === cutRef.current) {
      if (opts?.typed) refused.current.push({ grant: current.grant })
      return { ok: false, refused: false, message: en['editor.cut.field'] }
    }
    const r = await track(current.grant, editDocument(current.grant, current.draft, ops))
    // A refused probe loses nothing; a refused preview of something typed does.
    if (!r.ok && opts?.typed) refused.current.push({ grant: current.grant })
    // Only a refused operation carries a detail; an unreachable engine or a failed request does not.
    if (!r.ok) return { ok: false, refused: r.detail !== undefined, message: r.detail?.suggestion ? `${r.detail.message} (${r.detail.suggestion})` : r.message }
    return { ok: true, doc: r.doc }
  }, [track])
  const revalidate = useCallback(() => {
    setDoc((d) => (d ? { ...d, analysis: { ...d.analysis, stale: true } } : d))
    setTick((n) => n + 1)
  }, [setDoc])
  const undo = useCallback(() => rewrite(undoDoc), [rewrite])
  const redo = useCallback(() => rewrite(redoDoc), [rewrite])

  // Saving sends the draft with the hash of the file as last seen. A refusal is
  // never silent: it becomes a conflict banner or an error.
  const write = useCallback(
    async (current: DocState, baseHash: string | null): Promise<boolean> => {
      // The engine would only answer "unknown grant"; say what happened instead.
      if (current.grant === cutRef.current) {
        setError({ kind: 'save', message: en['editor.cut.field'] })
        return false
      }
      const text = current.draft
      setBusy('saving')
      const outcome = await saveDocument(current.grant, baseHash, text).finally(() => setBusy(null))
      if (outcome.kind === 'saved' && current.isNew) void window.tarmind.touchRecent(current.grant).then(refreshRecent, () => undefined)
      // Another graph is open by now: this answer is not about it.
      if (docRef.current?.grant !== current.grant) return outcome.kind === 'saved'
      if (outcome.kind === 'saved') {
        setError(null)
        const hash = outcome.hash
        setDoc((d) => (d ? saved(d, text, hash) : d))
        return true
      }
      if (outcome.kind === 'conflict') setDoc((d) => (d ? withConflict(d, { kind: 'changed', currentHash: outcome.currentHash }) : d))
      else if (outcome.kind === 'exists') setDoc((d) => (d ? withConflict(d, { kind: 'exists' }) : d))
      else if (outcome.kind === 'gone') setDoc((d) => (d ? withConflict(d, { kind: 'gone' }) : d))
      else setError({ kind: 'save', message: outcome.message })
      return false
    },
    [refreshRecent, setDoc],
  )
  /** In flight until its outcome is in the document, so whoever waits for it reads the new hash. */
  const saveWith = useCallback(
    async (baseHash: string | null): Promise<boolean> => {
      const current = docRef.current
      return current !== null && track(current.grant, write(current, baseHash))
    },
    [track, write],
  )

  /** Waits for the changes already sent and the render that follows each answer. */
  const settle = useCallback(async () => {
    await afterRender()
    while (inFlight.current.size > 0) {
      await Promise.allSettled([...inFlight.current.keys()])
      await afterRender()
    }
  }, [afterRender])
  /**
   * Waits for the changes of one graph that are on their way. True when they are all in its draft. Else the file is
   * left alone: because one was refused since `before`, which is said, or because another graph is open by now.
   */
  const settleChanges = useCallback(async (grant: string, before: number): Promise<boolean> => {
    const unanswered = () => [...inFlight.current].filter(([, about]) => about === grant).map(([request]) => request)
    if (unanswered().length > 0) setWaitingGrant(grant)
    // Not `settle`: that waits for a render, which never comes while the caller sits inside one scope of updates.
    // An answer writes docRef before it resolves, so the draft read after this is current.
    while (unanswered().length > 0) await Promise.allSettled(unanswered())
    setWaitingGrant((waiting) => (waiting === grant ? null : waiting))
    if (docRef.current?.grant !== grant) return false
    const lost = refused.current.slice(before).filter((r) => r.grant === grant)
    if (lost.length === 0) return true
    setError({ kind: 'save', message: lost.find((r) => r.reason)?.reason ?? t('editor.saveFailed.notInGraph') })
    return false
  }, [t])
  /**
   * The one way Save, Save and run and the leave question write the graph that is open now (saveQueue.ts).
   * `clean` says what to do with a draft that is already the file.
   */
  const settleAndWrite = useCallback(async (grant: string, clean: 'write' | 'skip'): Promise<boolean> => {
    const before = refused.current.length
    return saves.run(grant, async (begin, again) => {
      if (!(await settleChanges(grant, before))) return false
      begin()
      const current = docRef.current
      if (!current) return false
      const unchanged = !current.isNew && !isDirty(current)
      return unchanged && (again || clean === 'skip') ? true : saveWith(current.savedHash)
    })
  }, [saveWith, saves, settleChanges])
  const save = useCallback(async () => {
    const grant = docRef.current?.grant
    if (grant !== undefined) await settleAndWrite(grant, 'write')
  }, [settleAndWrite])

  /** The version of the file just saved, or null when it cannot be run: the header says why, or an error does. */
  const savedVersion = useCallback(async (current: DocState): Promise<string | null> => {
    const { analysis } = current
    if (!isDirty(current) && !analysis.stale) {
      if (runBlock(analysis) !== null) return null
      if (analysis.version !== undefined) return analysis.version
    }
    // The draft moved on during the write, so its analysis is not about the file.
    const r = await validateText(current.savedText)
    if (r?.status === 'valid' && r.version !== undefined) return r.version
    if (docRef.current?.grant !== current.grant) return null
    const reason = r?.parse_error ?? r?.diagnostics.find((d) => d.severity === 'error')?.message
    setError({ kind: 'run', message: reason ?? bridgeMessage(undefined) })
    return null
  }, [])
  // Asked again for the same graph before the first answer, it is the same request (#547).
  const [asking] = useState(() => ({ prepare: createOnce<RunReady>(), start: createOnce<string>() }))
  const prepareRun = useCallback(async (): Promise<RunReady | null> => {
    const grant = docRef.current?.grant
    if (grant === undefined) return null
    return asking.prepare(grant, async () => {
      // A refused save (conflict, gone, error) stops here: nothing runs from a file the person did not mean.
      if (!(await settleAndWrite(grant, 'skip'))) return null
      const current = docRef.current
      if (current?.grant !== grant || current.savedHash === null) return null
      // Nothing to save, but the file on disk is another one: the conflict banner asks about it.
      if (current.conflict) return null
      if (grant === cutRef.current) {
        setError({ kind: 'run', message: en['editor.cut.field'] })
        return null
      }
      const version = await savedVersion(current)
      if (version === null || docRef.current?.grant !== grant || docRef.current.conflict) return null
      setError(null)
      return { grant, hash: current.savedHash, version }
    })
  }, [asking, savedVersion, settleAndWrite])
  const startRun = useCallback(async (ready: RunReady, inputs: string[]): Promise<string | null> => {
    const current = docRef.current
    if (current?.grant !== ready.grant) return null
    return asking.start(ready.grant, async () => {
      const refuse = (message: string) => {
        setError({ kind: 'run', message })
        return null
      }
      if (ready.grant === cutRef.current) return refuse(en['editor.cut.field'])
      if (current.savedHash !== ready.hash || current.conflict) return refuse(t('runPanel.changed'))
      setBusy('starting')
      // The engine reads the file and starts nothing when it holds another version by now.
      const r = await runGrant(ready.grant, inputs, ready.version).finally(() => setBusy(null))
      return r.ok ? r.runId : refuse(r.message)
    })
  }, [asking, t])

  // "Keep mine": overwrite what is on disk now, knowing its hash. If the file is
  // gone (or someone created it), the choice is to create or replace it. It takes
  // its turn with the other saves (saveQueue.ts): two writes never start from one hash (#553).
  const keepMine = useCallback(async () => {
    const grant = docRef.current?.grant
    if (grant === undefined || !docRef.current?.conflict) return
    await saves.run(grant, async (begin, again) => {
      begin()
      const current = docRef.current
      const conflict = current?.conflict
      // A save succeeded while this one waited. Only text typed since is left to write; a Save may have joined this turn.
      if (!conflict) return current?.grant === grant && (!isDirty(current) || saveWith(current.savedHash))
      // A conflict found since is shown, and asked about anew.
      if (again) return false
      let base = conflict.kind === 'changed' ? conflict.currentHash : null
      if (conflict.kind === 'exists') {
        setBusy('saving')
        const stat = await statDocument(grant).finally(() => setBusy(null))
        if (docRef.current?.grant !== grant) return false
        base = stat?.exists ? (stat.hash ?? null) : null
      }
      return saveWith(base)
    })
  }, [saveWith, saves])

  const reload = useCallback(async () => {
    const current = docRef.current
    if (!current) return false
    setBusy('opening')
    const opened = await openDocument(current.grant).finally(() => setBusy(null))
    if (!opened.ok) {
      setError({ kind: 'open', message: opened.message })
      return false
    }
    setError(null)
    rewrite((d) => (d.grant === current.grant ? reloaded(d, opened.doc) : d))
    return true
  }, [rewrite])

  const reread = useCallback(async (wanted: () => boolean) => {
    const asked = docRef.current
    if (!asked) return false
    const opened = await openDocument(asked.grant)
    const now = docRef.current
    if (!wanted() || now?.grant !== asked.grant) return false
    if (!opened.ok) {
      setError({ kind: 'open', message: opened.message })
      return false
    }
    // The document took another version meanwhile; this answer may be the older one.
    if (now.savedHash !== asked.savedHash) return !isDirty(now)
    if (!isDirty(now)) {
      rewrite((d) => reloaded(d, opened.doc))
      return true
    }
    if (opened.doc.hash !== now.savedHash) setDoc((d) => (d ? withConflict(d, { kind: 'changed', currentHash: opened.doc.hash }) : d))
    return false
  }, [rewrite, setDoc])

  const dismissError = useCallback(() => setError(null), [])

  const discardAndLeave = useCallback(async () => {
    const pending = leave
    setLeave(null)
    if (pending) await attemptAction(pending.run)
  }, [attemptAction, leave])
  const cancelLeave = useCallback(() => setLeave(null), [])

  // "Save" in main's question. True only when nothing typed is left out of the file.
  const attemptSave = useCallback(async (): Promise<boolean> => {
    const before = askedAt.current ?? refused.current.length
    askedAt.current = null
    // What is already on its way first, so a field commits onto its result.
    await settle()
    // A field commits when it loses focus.
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
    await settle()
    if (refused.current.length !== before || holdsInput()) {
      // Over any older error: this is why the app did not close.
      setError({ kind: 'save', message: t('editor.saveFailed.notInGraph') })
      return false
    }
    const current = docRef.current
    if (!current || !isDirty(current)) return true
    const done = await settleAndWrite(current.grant, 'skip')
    await afterRender()
    return done
  }, [afterRender, settle, settleAndWrite, t])
  // Asked again while a save still runs, the same attempt answers.
  const attempt = useRef<Promise<boolean> | null>(null)
  const saveBeforeLeave = useCallback(() => {
    attempt.current ??= attemptSave()
      .then((done) => {
        if (!done) onSaveRefused?.()
        return done
      })
      .finally(() => (attempt.current = null))
    return attempt.current
  }, [attemptSave, onSaveRefused])
  // The leave prompt's "Save": the same attempt, so a field that is not in the graph stops it.
  const saveAndLeave = useCallback(async () => {
    const pending = leave
    if (!pending) return
    // A refusal counted since main last asked is not about this question.
    askedAt.current = null
    if (!(await saveBeforeLeave())) return
    setLeave(null)
    await attemptAction(pending.run)
  }, [attemptAction, leave, saveBeforeLeave])
  const leaveAsked = useCallback(() => {
    askedAt.current = refused.current.length
  }, [])
  useEffect(() => window.tarmind?.onSaveBeforeLeave?.(saveBeforeLeave, leaveAsked), [saveBeforeLeave, leaveAsked])

  // Main registers open files again after a restart and names those the engine did not take (#505).
  useGraphsLost((grants) => {
    const open = docRef.current?.grant
    if (open === undefined || !grants.includes(open)) return
    cutRef.current = open
    setCutGrant(open)
    setTyped(holdsInput())
  })

  useEngineChanges((state) => {
    if (state !== 'running') return
    // "Restart the engine" is stale advice once it runs.
    setError((e) => (e?.message === bridgeMessage(undefined) ? null : e))
    // Checking text needs no grant: a check that failed meanwhile is made again.
    if (docRef.current?.analysis.unreachable) revalidate()
  })

  // Validate the draft after a pause in typing. Answers for older text are ignored.
  const draft = doc?.draft
  const grant = doc?.grant
  const stale = doc?.analysis.stale
  useEffect(() => {
    if (draft === undefined || !stale) return
    const seq = ++validateSeq.current
    const timer = setTimeout(async () => {
      setDoc((d) => (d && d.draft === draft ? validating(d) : d))
      const result = await validateText(draft)
      if (seq !== validateSeq.current) return
      setDoc((d) => (d ? (result ? analyzed(d, draft, result) : validationFailed(d, draft)) : d))
    }, VALIDATE_DELAY_MS)
    return () => clearTimeout(timer)
  }, [draft, grant, stale, tick, setDoc])

  // A clean draft follows the file silently, a dirty one is told about the change
  // and chooses (spec F2.1, requirement 18).
  const checkFile = useCallback(async () => {
    const grant = docRef.current?.grant
    if (grant === undefined) return
    const stat = await statDocument(grant)
    if (!stat) return
    const now = docRef.current
    if (!now || now.grant !== grant) return
    const changed = stat.exists ? stat.hash !== now.savedHash : !now.isNew
    if (!changed) return
    if (stat.exists && !isDirty(now)) {
      const opened = await openDocument(grant)
      if (opened.ok) rewrite((d) => (d.grant === grant && !isDirty(d) ? reloaded(d, opened.doc) : d))
      return
    }
    setDoc((d) => (d && d.grant === grant ? withConflict(d, stat.exists ? (now.isNew ? { kind: 'exists' } : { kind: 'changed', currentHash: stat.hash ?? '' }) : { kind: 'gone' }) : d))
  }, [rewrite, setDoc])
  // On window focus, look at the file.
  useEffect(() => {
    if (!grant) return
    const onFocus = () => void checkFile()
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [grant, checkFile])

  // Shown as saving from the press on. Only of the graph on screen: another one is not held up by it.
  const waiting = doc !== null && doc.grant === waitingGrant
  return { doc, busy: busy ?? (waiting ? 'saving' : null), error, recent, disconnected: doc !== null && doc.grant === cutGrant, typed, leave, open, create, openRecent, close, type, applyOps, previewOps, revalidate, undo, redo, save, prepareRun, startRun, keepMine, reload, reread, checkFile, dismissError, saveAndLeave, discardAndLeave, cancelLeave }
}

