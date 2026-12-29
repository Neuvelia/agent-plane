import { Suspense, lazy, useEffect, useRef, useState } from 'react'
import { copyDisplayed } from '../clipboard'
import { useI18n } from '../i18n'
import { GraphIllustration } from '../ui/GraphIllustration'
import { Button } from '../ui/primitives'
import { GraphCanvas } from './GraphCanvas'
import { HeaderBar, VIEWS, type EditorView } from './HeaderBar'
import { ProblemsDrawer, StatusBar, issuesOf } from './IssuesPanel'
import { firstError, issueCounts, type FocusReq, type Issue } from './issues'
import { isDirty, runBlock, type DocState } from './doc'
import { Glyph } from './glyphs'
import { selectionFor, useSelection } from './selection'
import { SidePanel } from './SidePanel'
import { RunPanel } from './RunPanel'
import type { GraphDocument, RunReady } from './useGraphDocument'
import { LoadingState } from '../states'
import { useValuesPicker } from '../useRunValues'
import { TemplatePicker } from './TemplatePicker'
import { chord } from './Menu'

// The graph editor v2: one header row, a full-bleed canvas, the inspector on the
// right, and problems in a status bar that opens a drawer. The document, its
// history and every graph rule stay where they were (doc.ts, useGraphDocument.ts,
// the engine); this file only lays them out.

// CodeMirror is loaded when the editor is first shown, not at application start.
const YamlEditor = lazy(() => import('./YamlEditor').then((m) => ({ default: m.YamlEditor })))

const VIEW_KEY = 'tarmind.editor.view'
function loadView(): EditorView {
  try {
    const v = localStorage.getItem(VIEW_KEY)
    return (VIEWS as string[]).includes(v ?? '') ? (v as EditorView) : 'visual'
  } catch {
    return 'visual'
  }
}
function saveView(v: EditorView) {
  try {
    localStorage.setItem(VIEW_KEY, v)
  } catch {
    // Only the remembered view is lost.
  }
}

const DRAWER_KEY = 'tarmind.editor.problems'
function loadDrawer(): boolean | null {
  try {
    const v = localStorage.getItem(DRAWER_KEY)
    return v === 'open' ? true : v === 'closed' ? false : null
  } catch {
    return null
  }
}
function saveDrawer(open: boolean) {
  try {
    localStorage.setItem(DRAWER_KEY, open ? 'open' : 'closed')
  } catch {
    // Only the remembered choice is lost.
  }
}

export function EditorScreen({ g, onRun }: { g: GraphDocument; onRun?: (runId: string) => void }) {
  const { t } = useI18n()
  const { doc } = g
  // "New graph" first offers Blank or a template (F2.12); setup creates its pick directly.
  const [picker, setPicker] = useState(false)
  const newGraph = () => setPicker(true)

  // Ctrl/Cmd+S saves from anywhere on the screen; inside the editor CodeMirror has already handled it.
  // Not while a modal dialog (command palette, template picker) is open over the editor.
  useEffect(() => {
    if (!doc) return
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || !(e.ctrlKey || e.metaKey) || e.shiftKey || e.key.toLowerCase() !== 's') return
      if (document.querySelector('dialog[open]')) return
      e.preventDefault()
      void g.save()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [doc, g])

  return (
    <section className={`editor ev2${doc ? ' open' : ''}`} data-testid="editor">
      <h1 className="sr-only">{doc ? doc.label : t('editor.title')}</h1>
      {doc ? <Open key={doc.grant} g={g} doc={doc} onRun={onRun} onNew={newGraph} /> : <Start g={g} onNew={newGraph} />}
      {picker && (
        <TemplatePicker
          onCancel={() => setPicker(false)}
          onChoose={(draft, fill) => {
            setPicker(false)
            g.create(draft, fill)
          }}
        />
      )}
    </section>
  )
}

/** Error and leave banners, shared by the open editor and the start card. */
function Banners({ g }: { g: GraphDocument }) {
  const { t } = useI18n()
  return (
    <>
      {g.disconnected && g.doc && <CutOff key={g.doc.grant} doc={g.doc} typed={g.typed} />}
      {g.error && (
        <div className="v2-banner bad" role="alert" data-testid="editor-error">
          <span>{t(g.error.kind === 'open' ? 'editor.openFailed' : g.error.kind === 'edit' ? 'editor.opFailed' : g.error.kind === 'run' ? 'editor.runFailed' : 'editor.saveFailed', { message: g.error.message })}</span>
          <Button size="sm" className="ghost" onClick={g.dismissError}>
            {t('editor.dismiss')}
          </Button>
        </div>
      )}
      {g.leave && (
        <div className="v2-banner warn" role="alertdialog" aria-label={t('editor.leave')} data-testid="leave-prompt">
          <span id="leave-question">{t('editor.leave')}</span>
          <span className="row">
            <Button size="sm" variant="primary" onClick={() => void g.saveAndLeave()} data-testid="leave-save">
              {t('editor.leave.save')}
            </Button>
            <Button size="sm" variant="danger" onClick={() => void g.discardAndLeave()} data-testid="leave-discard">
              {t('editor.leave.discard')}
            </Button>
            <Button size="sm" onClick={g.cancelLeave} data-testid="leave-cancel">
              {t('editor.leave.cancel')}
            </Button>
          </span>
        </div>
      )}
    </>
  )
}

/** The restarted engine did not take the open graph back (#505): what that means for the text, and a way to keep it. */
function CutOff({ doc, typed }: { doc: DocState; typed: boolean }) {
  const { t } = useI18n()
  const [copied, setCopied] = useState<boolean | null>(null)
  const unsaved = doc.isNew || isDirty(doc)
  return (
    <div className="v2-banner warn" data-testid="graph-disconnected">
      {/* Not an alert: the engine notice above it already is one. */}
      <span role="status">
        {t(unsaved ? (doc.isNew ? 'editor.cut.new' : 'editor.cut.unsaved') : typed ? 'editor.cut.typed' : 'editor.cut.clean')}
        {unsaved && typed && ` ${t('editor.cut.fields')}`}
      </span>
      {unsaved && (
        <span className="row">
          <span role="status">{copied === null ? '' : t(copied ? 'editor.cut.copied' : 'editor.cut.copyFailed')}</span>
          <Button size="sm" variant="primary" onClick={() => void copyDisplayed(doc.draft).then(setCopied)} data-testid="graph-copy">
            {t('editor.cut.copy')}
          </Button>
        </span>
      )}
    </div>
  )
}

/** No graph open: open one, start one, or pick a recent one. */
function Start({ g, onNew }: { g: GraphDocument; onNew: () => void }) {
  const { t } = useI18n()
  return (
    <div className="ev2-start">
      <Banners g={g} />
      <div className="er-ecard ev2-start-card" data-testid="editor-empty">
        <GraphIllustration />
        <div className="er-ecard-head">
          <h2>{t('editor.title')}</h2>
          <p>{t('editor.empty')}</p>
        </div>
        <div className="row">
          <button type="button" className="btn pr" onClick={g.open} disabled={g.busy === 'opening'} data-testid="editor-open">
            <Glyph name="folder" />
            {g.busy === 'opening' ? t('editor.opening') : t('editor.open')} <kbd>{chord('O')}</kbd>
          </button>
          <button type="button" className="btn" onClick={onNew} data-testid="editor-new">
            <Glyph name="plus" />
            {t('editor.new')}
          </button>
        </div>
        <section className="ev2-recent" data-testid="editor-recent" aria-labelledby="ev2-recent-h">
          <h3 id="ev2-recent-h">{t('editor.recent')}</h3>
          {g.recent.length === 0 && <p className="er-help">{t('editor.recentEmpty')}</p>}
          <ul>
            {g.recent.map((r) => (
              <li key={r.id}>
                <button type="button" className="ev2-recent-row" onClick={() => g.openRecent(r.id)} data-testid="recent-graph">
                  <Glyph name="file" />
                  <span className="mono">{r.label}</span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </div>
  )
}

function Open({ g, doc, onRun, onNew }: { g: GraphDocument; doc: DocState; onRun?: (runId: string) => void; onNew: () => void }) {
  const { t } = useI18n()
  const [runInputs, setRunInputs] = useState('')
  const block = runBlock(doc.analysis)
  const [view, setViewState] = useState<EditorView>(loadView)
  const setView = (v: EditorView) => {
    saveView(v)
    setViewState(v)
  }
  const [focusReq, setFocusReq] = useState<FocusReq | null>(null)
  // One selection for the canvas, the find list, the Bindings panel and the inspectors.
  const selection = useSelection(doc.analysis.definition, doc.grant)
  // "Show values from run" and the chosen run's values live as long as this document is open (F2.3 requirement 16).
  const valuePicker = useValuesPicker(doc.analysis.definition?.id, doc.analysis.version)
  const issues = issuesOf(doc.analysis)
  const errorCount = issueCounts(issues).error
  // The drawer starts open when the graph opens with errors, unless the person chose; that choice is remembered.
  const [drawer, setDrawerState] = useState(() => loadDrawer() ?? errorCount > 0)
  const setDrawer = (next: boolean | ((d: boolean) => boolean)) =>
    setDrawerState((d) => {
      const v = typeof next === 'function' ? next(d) : next
      saveDrawer(v)
      return v
    })
  const readOnly = !!doc.analysis.parseError || !!doc.analysis.readonlyReasons?.length || !doc.analysis.definition
  // Choosing an issue (or "N errors block run") takes the person to the element, and to its line when the YAML is on screen.
  const focusIssue = (i: Issue) => {
    selection.select(selectionFor(i.target))
    setFocusReq((r) => ({ target: i.target, line: i.line, nonce: (r?.nonce ?? 0) + 1 }))
  }
  // Save and run saves, then shows the permissions of the saved file; the run starts from that panel (F3.9c requirement 8).
  const [ready, setReady] = useState<RunReady | null>(null)
  const [rereading, setRereading] = useState(false)
  const pressedFrom = useRef<Element | null>(null)
  // Pressing Save and run, Retry or Start run, closing the panel, a leave question and leaving the graph each begin
  // a new attempt. What an older attempt still waits for opens no panel and starts nothing.
  const attempt = useRef(0)
  const nextAttempt = () => {
    const mine = ++attempt.current
    setRereading(false)
    return () => attempt.current === mine
  }
  const closePanel = () => {
    nextAttempt()
    setReady(null)
  }
  // The question about unsaved changes comes first: what it would do is not decided under a panel.
  const asked = g.leave !== null
  useEffect(() => {
    if (asked) closePanel()
    return () => void attempt.current++
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [asked])
  const run = async () => {
    if (asked) return
    pressedFrom.current = document.activeElement
    const current = nextAttempt()
    const file = await g.prepareRun()
    if (current()) setReady(file)
  }
  const reread = async () => {
    const current = nextAttempt()
    setRereading(true)
    // When it could not be read, or the draft has unsaved changes, the panel stays with what is said now.
    const file = (await g.reread(current)) && current() ? await g.prepareRun() : undefined
    if (!current()) return
    setRereading(false)
    if (file !== undefined) setReady(file)
  }
  const startRun = async (file: RunReady) => {
    const current = nextAttempt()
    const id = await g.startRun(file, runInputs.split('\n').map((l) => l.trim()).filter(Boolean))
    if (current()) setReady(null)
    if (id) onRun?.(id)
  }

  // Ctrl/Cmd+Enter is Save and run; Escape closes the inspector.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return
      if (document.querySelector('dialog[open]')) return
      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && block === null && g.busy === null) {
        e.preventDefault()
        void run()
        return
      }
      const inField = e.target instanceof HTMLElement && !!e.target.closest('input,textarea,select,[role="menu"],[role="dialog"],[role="alertdialog"],.cm-editor')
      if (e.key === 'Escape' && !inField && selection.selection) selection.select(null)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  const empty = !!doc.analysis.definition && Object.keys(doc.analysis.definition.nodes).length === 0
  return (
    <div className={`er-main view-${view}`}>
      <HeaderBar
        g={g}
        doc={doc}
        view={view}
        onView={setView}
        block={block}
        errorCount={errorCount}
        onShowFirstError={() => {
          const first = firstError(issues)
          setDrawer(true)
          if (first) focusIssue(first)
        }}
        onRun={() => void run()}
        onNew={onNew}
      />
      <Banners g={g} />
      {ready && (
        <RunPanel
          g={g}
          doc={doc}
          ready={ready}
          returnTo={pressedFrom.current}
          rereading={rereading}
          onStart={() => void startRun(ready)}
          onReread={() => void reread()}
          onClose={closePanel}
        />
      )}
      {doc.conflict && (
        <div className="v2-banner warn" role="alert" data-testid="conflict-banner">
          <span>{t(doc.conflict.kind === 'changed' ? 'editor.conflict.changed' : doc.conflict.kind === 'gone' ? 'editor.conflict.gone' : 'editor.conflict.exists')}</span>
          <span className="row">
            {/* aria-disabled, not disabled: the pressed button keeps the keyboard focus. */}
            <Button size="sm" variant="primary" aria-disabled={g.busy !== null || undefined} onClick={() => g.busy === null && void g.keepMine()} data-testid="keep-mine">
              {t('editor.keepMine')}
            </Button>
            <Button size="sm" aria-disabled={g.busy !== null || undefined} onClick={() => g.busy === null && void g.reload()} disabled={doc.conflict.kind === 'gone'} data-testid="reload">
              {t('editor.reload')}
            </Button>
          </span>
        </div>
      )}

      <div className="er-work">
        {view !== 'yaml' && <GraphCanvas g={g} doc={doc} focusReq={focusReq} selection={selection} onYaml={() => setView('yaml')} />}
        {view !== 'visual' && (
          <section className="er-yaml" aria-label={t('editor.yaml')} data-testid="yaml-card">
            <div className="yaml-host">
              <Suspense fallback={<LoadingState />}>
                <YamlEditor value={doc.draft} onChange={g.type} onSave={() => void g.save()} onUndo={g.undo} onRedo={g.redo} label={t('editor.yamlLabel')} reveal={focusReq?.line ? { line: focusReq.line, nonce: focusReq.nonce } : undefined} />
              </Suspense>
            </div>
          </section>
        )}
        <SidePanel g={g} doc={doc} selection={selection} picker={valuePicker} focusReq={focusReq} readOnly={readOnly} runInputs={runInputs} onRunInputs={setRunInputs} />
      </div>

      <ProblemsDrawer analysis={doc.analysis} open={drawer} onFocus={focusIssue} onRetry={g.revalidate} />
      <StatusBar analysis={doc.analysis} open={drawer} onToggle={() => setDrawer((d) => !d)} version={doc.analysis.version} empty={empty} />
    </div>
  )
}
