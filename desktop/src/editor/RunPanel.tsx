import { useEffect, useRef } from 'react'
import { useI18n } from '../i18n'
import { PermissionsPanel } from '../permissionsView'
import { Button } from '../ui/primitives'
import { permissionsHead, usePermissions, type Permissions } from '../usePermissions'
import { isDirty, type DocState } from './doc'
import type { GraphDocument, RunReady } from './useGraphDocument'

// F3.9c requirement 8: what Save and run shows between the save and the start,
// the permissions of the saved file from New run's own panel and request. It
// informs: only a file other than the one shown keeps Start from starting, and
// useGraphDocument and the engine check that, not this dialog.
// A modal <dialog>: nothing in the editor can be pressed or typed under it.

interface Props {
  g: GraphDocument
  doc: DocState
  ready: RunReady
  /** What had the focus when Save and run was pressed. */
  returnTo: Element | null
  /** The file is being read again: what is on screen is about to be replaced, so nothing starts. */
  rereading: boolean
  onStart: () => void
  /** Reads the file again and shows the version found. */
  onReread: () => void
  onClose: () => void
}

/** Reading again: neither the last answer nor one that arrives meanwhile is about the file being read. */
const READING: Pick<Permissions, 'view' | 'pending'> = { view: { kind: 'checking' }, pending: true }

/** The answer for the file shown. When the editor holds another version by now, or the file no longer validates, it is another file. */
function shownPermissions(permissions: Permissions, doc: DocState, ready: RunReady): Pick<Permissions, 'view' | 'pending'> {
  const { view, pending } = permissions
  if (doc.savedHash !== ready.hash || doc.conflict || view?.kind === 'invalid') return { view: { kind: 'changed' }, pending: false }
  return { view: view ?? (pending ? { kind: 'checking' } : null), pending }
}

export function RunPanel({ g, doc, ready, returnTo, rereading, onStart, onReread, onClose }: Props) {
  const { t } = useI18n()
  const dialog = useRef<HTMLDialogElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const permissions = usePermissions(ready, onReread)
  const { view, pending } = rereading ? READING : shownPermissions(permissions, doc, ready)
  const head = permissionsHead({ view, pending })

  useEffect(() => {
    const d = dialog.current
    if (d && !d.open && typeof d.showModal === 'function') d.showModal()
    // The heading, not a button: a key still held from Save and run presses nothing here.
    heading.current?.focus()
    return () => {
      d?.close()
      // Save and run is disabled while it saves, so the browser may have forgotten it.
      if (returnTo instanceof HTMLElement) returnTo.focus()
    }
  }, [returnTo])

  // The editor has something to say or to ask, and says it under this dialog.
  const interrupted = g.error !== null || g.leave !== null || g.disconnected
  useEffect(() => {
    if (interrupted) onClose()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [interrupted])

  const started = useRef(false)
  const start = () => {
    if (started.current || rereading) return
    started.current = true
    onStart()
  }
  // An engine without the route has nothing to show: Save and run starts at once. Not after an answer was shown.
  const answered = useRef(false)
  useEffect(() => {
    if (permissions.view) answered.current = true
    else if (permissions.unsupported && !answered.current) start()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [permissions.view, permissions.unsupported])

  // Only the engine has seen the change: the editor looks too, so that its conflict banner has the choices.
  const unsaved = isDirty(doc)
  const unseen = !rereading && unsaved && !doc.conflict && permissions.view?.kind === 'changed'
  useEffect(() => {
    if (unseen) void g.checkFile()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [unseen])

  const starting = g.busy === 'starting'
  const retry = () => {
    if (started.current) return
    // Its button goes away while the answer is awaited.
    heading.current?.focus()
    // `permissions.retry` reads the file again only when the engine's answer was about another version.
    if (view?.kind === 'changed' && permissions.view?.kind !== 'changed') onReread()
    permissions.retry()
  }
  // Nothing to read again: the conflict banner has the choices, or the editor holds the new version with unsaved changes on it.
  const mayRetry = view?.kind !== 'changed' || !(doc.conflict || (unsaved && doc.savedHash !== ready.hash))
  return (
    <dialog
      ref={dialog}
      className="picker run-panel"
      aria-labelledby="run-panel-title"
      aria-describedby="run-panel-lede"
      data-testid="run-panel"
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
    >
      <h2 id="run-panel-title" ref={heading} tabIndex={-1}>
        {t('runPanel.title', { label: doc.label })}
      </h2>
      <p id="run-panel-lede" className="mu">
        {t('runPanel.lede')}
      </p>
      <div className="picker-scroll run-panel-body">
        <p className="run-panel-head" role="status" data-testid="run-panel-status" data-state={head ? (head.note ?? 'checking') : 'ready'}>
          {head ? t(head.head.key, head.head.params) : t('newrun.head.ready')}
        </p>
        {unsaved && view?.kind !== 'changed' && (
          <p className="perm-note perm-warn" role="status" data-testid="run-panel-unsaved">
            {t('runPanel.unsaved')}
          </p>
        )}
        <PermissionsPanel view={view} retry={mayRetry ? retry : undefined} />
        {doc.conflict && (
          <p className="perm-note" data-testid="run-panel-conflict">
            {t('runPanel.conflict')}
          </p>
        )}
      </div>
      <div className="row picker-actions">
        <Button onClick={onClose} data-testid="run-panel-cancel">
          {t('runPanel.cancel')}
        </Button>
        {/* aria-disabled, not disabled: the pressed button keeps the keyboard focus. */}
        <Button variant="primary" aria-disabled={starting || rereading || undefined} onClick={start} data-testid="run-panel-start">
          {t(starting ? 'editor.starting' : 'runPanel.start')}
        </Button>
      </div>
    </dialog>
  )
}
