import { useRef, useState } from 'react'
import { Menu, MenuItem, focusForClick, focusForKey, type MenuFocus } from './editor/Menu'
import { bridgeMessage } from './engine'
import { useI18n } from './i18n'
import type { ExportFormat, RunExportResult } from './types'

// "Export…" in the run inspector's bar (F3.7c, ADR-0100): save the run as export
// format v1, JSON or CSV. Main reads the document from the engine, asks for the
// file and writes it; this control sends a run id and a format and shows the
// answer. A cancelled dialog says nothing.

export type ExportBlock = 'loading' | 'running' | 'notStored'

/** Why a run cannot be exported now, from what its stream and the store said; null when it can. */
export function exportBlock(run: { status: string; eventCount: number }, lost: string | null): ExportBlock | null {
  if (lost === 'storage') return 'notStored'
  if (run.eventCount === 0) return 'loading'
  return run.status === 'running' ? 'running' : null
}

const FORMATS: readonly ExportFormat[] = ['json', 'csv']

export function RunExport({ runId, block, className }: { runId: string; block: ExportBlock | null; className: string }) {
  const { t } = useI18n()
  const button = useRef<HTMLButtonElement>(null)
  const [focus, setFocus] = useState<MenuFocus | null>(null)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<RunExportResult | null>(null)
  const off = busy || block !== null
  const open = focus !== null && !off

  const show = (where: MenuFocus) => {
    if (off) return
    setResult(null)
    setFocus(where)
  }
  const close = (options?: { refocus: boolean }) => {
    setFocus(null)
    if (options?.refocus) button.current?.focus()
  }
  const save = async (format: ExportFormat) => {
    close({ refocus: true })
    setBusy(true)
    try {
      setResult(await window.tarmind.exportRun(runId, format))
    } catch (e) {
      setResult({ ok: false, code: 'unavailable', message: bridgeMessage(e) })
    } finally {
      setBusy(false)
    }
  }

  return (
    <span className="ri-export">
      {result?.ok && (
        <span className="ri-export-note mu" role="status" data-testid="run-export-done">
          {t('export.saved', { name: result.name })}
        </span>
      )}
      {result && !result.ok && !result.canceled && (
        <span className="ri-export-note ri-bad" role="alert" data-testid="run-export-problem" data-code={result.code}>
          {t('export.failed', { message: result.message })}
        </span>
      )}
      <button
        ref={button}
        type="button"
        className={className}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-disabled={off || undefined}
        aria-describedby={block ? 'run-export-reason' : undefined}
        title={block ? t(`export.block.${block}`) : undefined}
        onClick={(e) => (open ? close() : show(focusForClick(e)))}
        onKeyDown={(e) => {
          const where = focusForKey(e.key)
          if (!where) return
          e.preventDefault()
          show(where)
        }}
        data-testid="run-export"
      >
        {t('export.button')}
      </button>
      {block && (
        <span id="run-export-reason" className="sr-only" data-testid="run-export-reason">
          {t(`export.block.${block}`)}
        </span>
      )}
      <Menu open={open} anchor={button.current && { kind: 'element', el: button.current, align: 'end' }} onClose={close} label={t('export.menu')} width={200} initialFocus={focus ?? 'container'} testId="run-export-menu">
        {FORMATS.map((format) => (
          <MenuItem key={format} label={t(`export.format.${format}`)} onSelect={() => void save(format)} testId={`run-export-${format}`} />
        ))}
      </Menu>
    </span>
  )
}
