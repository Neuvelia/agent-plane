import type { UpstreamDiff } from './diffModel'
import { displayText } from './editor/valueText'
import type { MessageKey } from './i18n'
import { useI18n } from './i18n/context'
import type { DiffFileView } from './reducer'
import { SafeText } from './safeText'
import { Tag } from './ui/primitives'

// The recorded diff of one attempt (attempt_diff, ADR-0026), as plain text.
// Patches come from the workspace and are untrusted: they are rendered as text
// nodes only, never as markup, and the engine already bounds each file and
// attempt. Every closed-vocabulary value is localized; anything else is shown as
// it came, so a newer engine never makes a file disappear from the view.

const CHANGES: Record<string, MessageKey> = {
  added: 'diff.change.added',
  modified: 'diff.change.modified',
  deleted: 'diff.change.deleted',
  mode: 'diff.change.mode',
}

const OMITTED: Record<string, MessageKey> = {
  binary: 'diff.omitted.binary',
  too_large: 'diff.omitted.too_large',
  ignored: 'diff.omitted.ignored',
  budget: 'diff.omitted.budget',
  unreadable: 'diff.omitted.unreadable',
}

// Capture diagnostics (E_DIFF_*, ADR-0026 Q9) with their own wording; any other code is "incomplete (code)".
const DIAGNOSTICS: Record<string, MessageKey> = {
  E_DIFF_GIT_UNAVAILABLE: 'diff.diagnostic.gitUnavailable',
}

/** The class of one patch line: added, deleted, a hunk header or context. */
export function lineKind(line: string): 'add' | 'del' | 'hunk' | 'ctx' {
  if (line.startsWith('@@')) return 'hunk'
  if (line.startsWith('+')) return 'add'
  if (line.startsWith('-')) return 'del'
  return 'ctx'
}

/** A diff line without the CR of a CRLF file's line ending; any other CR stays to be marked. */
export const withoutCR = (line: string): string => line.replace(/\r$/, '')

function Patch({ text }: { text: string }) {
  const lines = text.endsWith('\n') ? text.slice(0, -1).split('\n') : text.split('\n')
  return (
    <pre className="log diff" data-testid="diff-patch" tabIndex={0}>
      {lines.map((line, i) => (
        <span key={i} className={`diff-${lineKind(line)}`}>
          <SafeText text={withoutCR(line)} />
          {'\n'}
        </span>
      ))}
    </pre>
  )
}

function FileBody({ file }: { file: DiffFileView }) {
  const { t } = useI18n()
  const reason = file.omittedReason
  return (
    <>
      {file.patch ? (
        <Patch text={file.patch} />
      ) : (
        <div className="mu" data-testid="diff-omitted">
          {reason ? (OMITTED[reason] ? t(OMITTED[reason]) : t('diff.omitted.other', { reason: displayText(reason) })) : t('diff.noLineChange')}
        </div>
      )}
      {file.truncated && <div className="mu">{t('diff.truncated')}</div>}
      {file.redacted && <div className="mu">{t('diff.redacted')}</div>}
    </>
  )
}

export function DiffFile({ file }: { file: DiffFileView }) {
  const { t } = useI18n()
  const change = CHANGES[file.change]
  return (
    <details className="diff-file" data-testid="diff-file">
      <summary>
        <span className="mono"><SafeText text={file.path} /></span> <Tag>{change ? t(change) : displayText(file.change)}</Tag>{' '}
        <span className="mu">{t('diff.lines', { added: file.addedLines, deleted: file.deletedLines })}</span>
      </summary>
      <FileBody file={file} />
    </details>
  )
}

/**
 * The files of one recorded attempt diff, collapsed; a capture problem is said, never hidden.
 * With `files={false}` only the status lines are shown (the caller lists the files itself).
 */
export function DiffFiles({ diff, files = true }: { diff: UpstreamDiff; files?: boolean }) {
  const { t } = useI18n()
  const diagnostic = diff.diagnosticCode ? DIAGNOSTICS[diff.diagnosticCode] : undefined
  return (
    <div className="stack diff-files" data-testid="diff-files">
      {diff.diagnosticCode && (
        <div className="err" data-testid="diff-diagnostic">
          {diagnostic ? t(diagnostic) : t('diff.incomplete', { code: displayText(diff.diagnosticCode) })}
        </div>
      )}
      {!diff.complete && (
        <div className="mu" data-testid="diff-partial">
          {t('diff.partial')}
        </div>
      )}
      {diff.complete && diff.files.length === 0 && diff.moreFiles === 0 && <div className="mu">{t('diff.none')}</div>}
      {files && diff.files.map((f) => <DiffFile key={f.path} file={f} />)}
      {diff.moreFiles > 0 && <div className="mu">{t('approval.context.more', { count: diff.moreFiles })}</div>}
    </div>
  )
}
