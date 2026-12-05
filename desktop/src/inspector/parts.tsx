import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { useI18n } from '../i18n/context'
import { filesModel } from '../nodeDetail'
import { NODE_NOT_OBSERVED, NOT_OBSERVED } from '../nodeDetailView'
import type { Attempt, AttemptDiffFile, CheckView, NodeView, RunView } from '../reducer'
import { Check, Cross } from './glyphs'

// Building blocks of the detail column (F2.5g). Every value is untrusted run
// data rendered as text: no HTML, no links built from values.

/** A numbered section: "1 The agent changed". */
export function Section({ n, title, muted, children, testId }: { n?: number; title: ReactNode; muted?: boolean; children?: ReactNode; testId?: string }) {
  return (
    <section className="ri-sec" data-testid={testId}>
      <h3 className={muted ? 'mu' : undefined}>
        {n !== undefined && (
          <span className="n" aria-hidden="true">
            {n}
          </span>
        )}
        {title}
      </h3>
      {children}
    </section>
  )
}

export interface TabSpec<T extends string> {
  value: T
  label: string
  testId?: string
}

/**
 * View switch drawn as tabs with an underline that slides to the chosen view. The
 * buttons are plain toggle buttons (aria-pressed) in a labelled group, like the
 * app's segmented controls: the app has no ARIA tab widgets (a11y-static test).
 */
export function Tabs<T extends string>({ tabs, value, onChange, label }: { tabs: TabSpec<T>[]; value: T; onChange: (v: T) => void; label: string }) {
  const list = useRef<HTMLDivElement>(null)
  const [bar, setBar] = useState<{ x: number; w: number } | null>(null)
  const labels = tabs.map((t) => t.label).join('|')
  useLayoutEffect(() => {
    const el = list.current?.querySelector<HTMLElement>('[aria-pressed="true"]')
    if (el) setBar({ x: el.offsetLeft, w: el.offsetWidth })
  }, [value, labels])
  return (
    <div className="ri-tabs" role="group" aria-label={label} ref={list}>
      {tabs.map((t) => (
        <button key={t.value} type="button" aria-pressed={t.value === value} onClick={() => onChange(t.value)} data-testid={t.testId}>
          {t.label}
        </button>
      ))}
      {bar && <span className="ri-tabbar" style={{ transform: `translateX(${bar.x}px)`, width: bar.w }} aria-hidden="true" />}
    </div>
  )
}

const CHANGE_LETTER: Record<string, string> = { added: 'A', modified: 'M', deleted: 'D', mode: 'M' }
const MAX_PATCH_LINES = 400

function Patch({ file }: { file: AttemptDiffFile }) {
  const { t } = useI18n()
  if (!file.patch) return null
  const lines = file.patch.replace(/\n$/, '').split('\n')
  const shown = lines.slice(0, MAX_PATCH_LINES)
  return (
    <pre className="ri-code" tabIndex={0} aria-label={t('ri.changed.patch', { path: file.path })} data-testid="ri-patch">
      {shown.map((line, i) => (
        <span key={i} className={line.startsWith('+') ? 'a' : line.startsWith('-') ? 'r' : line.startsWith('@@') ? 'h' : undefined}>
          {line || ' '}
        </span>
      ))}
      {lines.length > shown.length && <span className="h">{t('ri.changed.moreLines', { count: lines.length - shown.length })}</span>}
    </pre>
  )
}

function DiffFile({ file }: { file: AttemptDiffFile }) {
  const { t } = useI18n()
  return (
    <>
      <div className="ri-row" data-testid="ri-file">
        <span className={`ri-chg ${file.change}`} title={file.change}>
          {CHANGE_LETTER[file.change] ?? '?'}
        </span>
        <span className="v mono">{file.path}</span>
        {file.binary ? <span className="mu">{t('ri.changed.binary')}</span> : null}
        <span className="ri-add">+{file.addedLines}</span>
        <span className="ri-del">−{file.deletedLines}</span>
      </div>
      {file.omittedReason ? <div className="ri-row mu">{t('ri.changed.omitted', { reason: file.omittedReason })}</div> : <Patch file={file} />}
      {(file.truncated || file.redacted) && <div className="ri-row mu small">{[file.truncated && t('ri.changed.truncated'), file.redacted && t('ri.changed.redacted')].filter(Boolean).join(' · ')}</div>}
    </>
  )
}

/** What the attempt changed: recorded diffs when the run had them, else the Git-observed paths. */
export function ChangedCard({ run, node, attempt, kind }: { run: RunView; node: NodeView; attempt?: Attempt; kind?: string }) {
  const { t } = useI18n()
  const diffs = attempt?.diffs
  if (diffs && diffs.files.length > 0)
    return (
      <div className="ri-card" data-testid="ri-changed">
        {diffs.files.map((f) => (
          <DiffFile key={f.path} file={f} />
        ))}
        {diffs.summary && diffs.summary.omittedFiles > 0 && <div className="ri-row mu">{t('ri.changed.omittedFiles', { count: diffs.summary.omittedFiles })}</div>}
      </div>
    )
  const model = filesModel(run, node, attempt, kind)
  if (!model.observed) {
    const key = model.nodeNotObserved ? NODE_NOT_OBSERVED[model.nodeNotObserved] : NOT_OBSERVED[model.notObserved ?? 'not_recorded']
    return (
      <div className="ri-card" data-testid="ri-changed">
        <div className="ri-row mu">{t(key)}</div>
      </div>
    )
  }
  return (
    <div className="ri-card" data-testid="ri-changed">
      {model.observed.length === 0 && <div className="ri-row mu">{t('ri.changed.none')}</div>}
      {model.observed.map((path) => (
        <div className="ri-row" key={path} data-testid="ri-file">
          <span className="v mono">{path}</span>
        </div>
      ))}
      {model.observed.length > 0 && <div className="ri-row mu small">{t('ri.changed.noContents')}</div>}
    </div>
  )
}

const MAX_EVIDENCE_CHARS = 8 * 1024

/** The check's verdict, reason, evidence and scope, in one card. */
export function CheckCard({ check }: { check: CheckView }) {
  const { t } = useI18n()
  const red = check.verdict === 'red'
  const scope = check.changedFilesScope
  return (
    <div className="ri-card" data-testid="ri-check">
      <div className="ri-row">
        <span role="img" aria-label={t(red ? 'ri.check.red' : check.verdict === 'green' ? 'ri.check.green' : 'ri.check.unknown')} className="ri-glyph">
          {red ? <Cross size={14} /> : check.verdict === 'green' ? <Check size={14} /> : <Cross size={14} stroke="var(--muted)" />}
        </span>
        <b className={`v${red ? ' ri-bad' : ''}`} data-testid="ri-check-reason">
          {check.reason || t('ri.check.noReason')}
        </b>
        <span className="mono mu">{check.kind}</span>
      </div>
      {check.evidence.map((e, i) => (
        <div key={i}>
          {e.exitCode !== undefined && (
            <div className="ri-row">
              <span className="k">{t('ri.check.exit')}</span>
              <span className="v mono">{e.exitCode}</span>
            </div>
          )}
          {e.path && (
            <div className="ri-row">
              <span className="k">{t('ri.check.path')}</span>
              <span className="v mono">{e.path}</span>
            </div>
          )}
          {e.reference && (
            <div className="ri-row">
              <span className="k">{t('ri.check.reference')}</span>
              <span className="v mono">
                {e.reference.kind}={e.reference.state}
                {e.reference.reason ? ` (${e.reference.reason})` : ''}
              </span>
            </div>
          )}
          {[e.stdout, e.stderr].filter((x): x is string => !!x).map((text, j) => (
            <pre key={j} className="ri-code plain" tabIndex={0} aria-label={t(j === 0 && e.stdout ? 'ri.check.stdout' : 'ri.check.stderr')} data-testid="ri-evidence">
              {text.length > MAX_EVIDENCE_CHARS ? `${text.slice(0, MAX_EVIDENCE_CHARS)}\n…` : text.replace(/\n$/, '')}
            </pre>
          ))}
          {e.omitted ? <div className="ri-row mu small">{t('ri.check.omitted', { count: e.omitted })}</div> : null}
        </div>
      ))}
      {scope && (
        <div className="ri-row">
          <span className="k">{t('ri.check.scope')}</span>
          <span className="v">{scope.scopeRedacted ? t('check.allowedRedacted') : t('ri.check.scopeValue', { count: scope.observedCount, allowed: scope.allowedPaths.join(', ') || '—' })}</span>
          <span className={`ri-tag ${red ? 'bad' : 'ok'}`}>
            {red ? <Cross size={11} stroke="currentColor" /> : <Check size={12} stroke="currentColor" />}
            {t(red ? 'ri.check.outOfScope' : 'ri.check.inScope')}
          </span>
        </div>
      )}
      {check.checkedInputs.length > 0 && (
        <div className="ri-row">
          <span className="k">{t('ri.check.inputs')}</span>
          <span className="v mono">{check.checkedInputs.join(', ')}</span>
        </div>
      )}
    </div>
  )
}

export function Skeleton() {
  return (
    <div className="ri-card ri-skel" aria-hidden="true">
      <div className="ri-sk" style={{ width: '40%' }} />
      <div className="ri-sk" style={{ width: '75%' }} />
      <div className="ri-sk" style={{ width: '60%' }} />
    </div>
  )
}
