import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { en } from '../i18n/en'
import { bridgeMessage, useEngineChanges, useGraphsLost } from '../engine'
import type { GraphGrantResult, RecentGraph } from '../types'
import { useI18n } from '../i18n'
import type { Op, OpenResponse, OpResult } from './types'
import { createOpQueue, type OpQueue } from './opQueue'
import { analyzed, edited, fromNew, fromOpen, isDirty, newGraphText, redo as redoDoc, reloaded, saved, shownVersion, type as typeDoc, undo as undoDoc, validating, validationFailed, withConflict, type DocState } from './doc'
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
  /** Saves a changed draft, then starts a run of the saved file. Returns the run id, or null when nothing started. */
  saveAndRun: (inputs: string[]) => Promise<string | null>
  keepMine: () => Promise<void>
  reload: () => Promise<void>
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
  // Requests the engine has not answered yet, those of them that change the
  // draft, and how many changes were refused or dropped.
  const inFlight = useRef(new Set<Promise<unknown>>())
  const writing = useRef(0)
  const refused = useRef(0)
  /** The edits of one grant: a graph opened later does not wait for those of the last one. */
  const queueRef = useRef<{ grant: string; queue: OpQueue } | null>(null)
  /** Counts changes of the draft that are not edits (typing, undo, redo, reload): a waiting edit gives way to them. */
  const rewrites = useRef(0)
  const errorRef = useRef(error)
  errorRef.current = error
  /** `refused` as it was when main started asking the person about leaving. */
  const askedAt = useRef<number | null>(null)
  const track = useCallback(<T,>(request: Promise<T>): Promise<T> => {
    const tracked: Promise<T> = request.finally(() => inFlight.current.delete(tracked))
    inFlight.current.add(tracked)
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
      askedAt.current ??= refused.current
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
    window.agentplane?.setUnsaved?.(now)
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

  const closeGrant = (grant: string) => void window.agentplane.closeGraph(grant).catch(() => undefined)

  // Every action the person asks for ends here if the bridge rejects: nothing fails in silence.
  const attemptAction = useCallback((action: () => Promise<void>) => action().catch((e) => setError({ kind: 'open', message: bridgeMessage(e) })), [])

  // F2.13: the edits that fill a new template draft, applied as one edit of the
  // text just created. A refusal keeps the F2.12 draft and is reported; text the
  // person typed meanwhile wins, as for any operation.
  const fillNew = useCallback(async (grant: string, text: string, fill: Op[]) => {
    if (fill.length === 0) return
    const written = beginWrite()
    try {
      const r = await track(editDocument(grant, text, fill))
      if (!r.ok) {
        refused.current++
        setError({ kind: 'edit', message: r.detail?.suggestion ? `${r.detail.message} (${r.detail.suggestion})` : r.message })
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

  const open = useCallback(() => guarded(async () => adopt(await window.agentplane.openGraph(), 'open')), [adopt, guarded])
  const create = useCallback((draft?: (label: string) => string | null, fill?: Op[]) => guarded(async () => adopt(await window.agentplane.newGraph(), 'new', draft, fill)), [adopt, guarded])
  const openRecent = useCallback((id: string) => guarded(async () => adopt(await window.agentplane.openRecentGraph(id), 'open')), [adopt, guarded])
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
    const drop = (message: string): ApplyResult => {
      refused.current++
      return { ok: false, message, kept: true }
    }
    const changed = 'the text changed while the operation ran'
    const current = docRef.current
    if (current?.grant !== asked.grant || rewrites.current !== asked.rewrites || asked.giveUp) return drop(changed)
    // No request: no engine knows this grant, so no verdict can come (#505).
    if (current.grant === cutRef.current) {
      if (!quiet) setError({ kind: 'edit', message: en['editor.cut.field'] })
      return drop(en['editor.cut.field'])
    }
    const text = current.draft
    const r = await editDocument(current.grant, text, ops)
    if (!r.ok) {
      refused.current++
      const message = r.detail?.suggestion ? `${r.detail.message} (${r.detail.suggestion})` : r.message
      if (!quiet) setError({ kind: 'edit', message })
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
      return await track(queueRef.current.queue.run(ops, (giveUp) => sendOps({ ...asked, giveUp }, ops, opts?.quiet)))
    } finally {
      written()
    }
  }, [beginWrite, sendOps, track])
  const previewOps = useCallback(async (ops: Op[], opts?: { typed?: boolean }): Promise<PreviewResult> => {
    const current = docRef.current
    if (!current) return { ok: false, refused: false, message: 'no graph is open' }
    if (current.grant === cutRef.current) {
      if (opts?.typed) refused.current++
      return { ok: false, refused: false, message: en['editor.cut.field'] }
    }
    const r = await track(editDocument(current.grant, current.draft, ops))
    // A refused probe loses nothing; a refused preview of something typed does.
    if (!r.ok && opts?.typed) refused.current++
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
  const saveWith = useCallback(
    async (baseHash: string | null): Promise<boolean> => {
      const current = docRef.current
      if (!current) return false
      // The engine would only answer "unknown grant"; say what happened instead.
      if (current.grant === cutRef.current) {
        setError({ kind: 'save', message: en['editor.cut.field'] })
        return false
      }
      const text = current.draft
      setBusy('saving')
      const outcome = await track(saveDocument(current.grant, baseHash, text)).finally(() => setBusy(null))
      if (outcome.kind === 'saved') {
        setError(null)
        const wasNew = current.isNew
        const hash = outcome.hash
        setDoc((d) => (d && d.grant === current.grant ? saved(d, text, hash) : d))
        if (wasNew) void window.agentplane.touchRecent(current.grant).then(refreshRecent, () => undefined)
        return true
      }
      if (outcome.kind === 'conflict') setDoc((d) => (d ? withConflict(d, { kind: 'changed', currentHash: outcome.currentHash }) : d))
      else if (outcome.kind === 'exists') setDoc((d) => (d ? withConflict(d, { kind: 'exists' }) : d))
      else if (outcome.kind === 'gone') setDoc((d) => (d ? withConflict(d, { kind: 'gone' }) : d))
      else setError({ kind: 'save', message: outcome.message })
      return false
    },
    [refreshRecent, setDoc, track],
  )

  /** Waits for the changes already sent and the render that follows each answer. */
  const settle = useCallback(async () => {
    await afterRender()
    while (inFlight.current.size > 0) {
      await Promise.allSettled([...inFlight.current])
      await afterRender()
    }
  }, [afterRender])
  /** True when every change sent before the call is in the draft; else says why and the file is left alone. */
  const settleChanges = useCallback(async (): Promise<boolean> => {
    const before = refused.current
    // Not `settle`: that waits for a render, which never comes while the caller sits inside one scope of updates.
    // An answer writes docRef before it resolves, so the draft read after this is current.
    while (inFlight.current.size > 0) await Promise.allSettled([...inFlight.current])
    if (refused.current === before) return true
    setError({ kind: 'save', message: t('editor.saveFailed.notInGraph') })
    return false
  }, [t])
  // A second Save while the first waits or writes is the same save (#547).
  const pendingSave = useRef<Promise<void> | null>(null)
  const save = useCallback(() => {
    pendingSave.current ??= (async () => {
      if (!(await settleChanges())) return
      const current = docRef.current
      if (current) await saveWith(current.savedHash)
    })().finally(() => (pendingSave.current = null))
    return pendingSave.current
  }, [saveWith, settleChanges])

  const pendingRun = useRef<Promise<string | null> | null>(null)
  const startRun = useCallback(
    async (inputs: string[]): Promise<string | null> => {
      if (!(await settleChanges())) return null
      const current = docRef.current
      if (!current) return null
      // A refused save (conflict, gone, error) stops here: nothing runs from a file the person did not mean.
      if (current.isNew || isDirty(current)) {
        if (!(await saveWith(current.savedHash))) return null
      }
      if (current.grant === cutRef.current) {
        setError({ kind: 'run', message: en['editor.cut.field'] })
        return null
      }
      setBusy('starting')
      const r = await runGrant(current.grant, inputs, shownVersion(docRef.current?.analysis ?? current.analysis)).finally(() => setBusy(null))
      if (!r.ok) {
        setError({ kind: 'run', message: r.message })
        return null
      }
      return r.runId
    },
    [saveWith, settleChanges],
  )
  // A second Save and run while the first waits starts nothing more (#547).
  const saveAndRun = useCallback(
    (inputs: string[]): Promise<string | null> => {
      pendingRun.current ??= startRun(inputs).finally(() => (pendingRun.current = null))
      return pendingRun.current
    },
    [startRun],
  )

  // "Keep mine": overwrite what is on disk now, knowing its hash. If the file is
  // gone (or someone created it), the choice is to create or replace it.
  const keepMine = useCallback(async () => {
    const c = docRef.current?.conflict
    if (!c) return
    if (c.kind === 'changed') await saveWith(c.currentHash)
    else if (c.kind === 'gone') await saveWith(null)
    else {
      const stat = await statDocument(docRef.current!.grant)
      await saveWith(stat?.exists ? (stat.hash ?? null) : null)
    }
  }, [saveWith])

  const reload = useCallback(async () => {
    const current = docRef.current
    if (!current) return
    setBusy('opening')
    const opened = await openDocument(current.grant).finally(() => setBusy(null))
    if (!opened.ok) {
      setError({ kind: 'open', message: opened.message })
      return
    }
    setError(null)
    rewrite((d) => (d.grant === current.grant ? reloaded(d, opened.doc) : d))
  }, [rewrite])

  const dismissError = useCallback(() => setError(null), [])

  const discardAndLeave = useCallback(async () => {
    const pending = leave
    setLeave(null)
    if (pending) await attemptAction(pending.run)
  }, [attemptAction, leave])
  const cancelLeave = useCallback(() => setLeave(null), [])

  // "Save" in main's question. True only when nothing typed is left out of the file.
  const attemptSave = useCallback(async (): Promise<boolean> => {
    const before = askedAt.current ?? refused.current
    askedAt.current = null
    // What is already on its way first, so a field commits onto its result.
    await settle()
    // A field commits when it loses focus.
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur()
    await settle()
    if (refused.current !== before || holdsInput()) {
      // Over any older error: this is why the app did not close.
      setError({ kind: 'save', message: t('editor.saveFailed.notInGraph') })
      return false
    }
    const current = docRef.current
    if (!current || !isDirty(current)) return true
    const done = await saveWith(current.savedHash)
    await afterRender()
    return done
  }, [afterRender, saveWith, settle, t])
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
    askedAt.current = refused.current
  }, [])
  useEffect(() => window.agentplane?.onSaveBeforeLeave?.(saveBeforeLeave, leaveAsked), [saveBeforeLeave, leaveAsked])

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

  // On window focus, look at the file: a clean draft follows the file silently, a
  // dirty one is told about the change and chooses (spec F2.1, requirement 18).
  useEffect(() => {
    if (!grant) return
    const onFocus = async () => {
      const current = docRef.current
      if (!current || current.grant !== grant) return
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
    }
    window.addEventListener('focus', onFocus)
    return () => window.removeEventListener('focus', onFocus)
  }, [grant, rewrite, setDoc])

  return { doc, busy, error, recent, disconnected: doc !== null && doc.grant === cutGrant, typed, leave, open, create, openRecent, close, type, applyOps, previewOps, revalidate, undo, redo, save, saveAndRun, keepMine, reload, dismissError, saveAndLeave, discardAndLeave, cancelLeave }
}

