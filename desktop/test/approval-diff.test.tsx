import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import diffEvents from './fixtures/agent-diff-approval.json'
import approveEvents from './fixtures/demo-approve.json'
import { MAX_CONTEXT_FILES, approvalContext } from '../src/approvalContext'
import { lineKind } from '../src/diffView'
import { NodePanel } from '../src/NodePanel'
import { I18nProvider } from '../src/i18n/context'
import { en } from '../src/i18n/en'
import { pl } from '../src/i18n/pl'
import { MAX_DIFF_FILES, nodeView, reduceAll } from '../src/reducer'
import type { ApEvent } from '../src/types'

// agent-diff-approval.json is engine output (internal/runtime/desktop_diff_fixture_test.go):
// loop Agent "work" with attempt diff capture (schema 12, ADR-0026), red then green, feeding
// the human node "approve". Attempt 1 edits outside.go and src/a.go; attempt 2 restores
// outside.go and adds src/b.go and the binary src/logo.bin.
const recorded = diffEvents as unknown as ApEvent[]
const waiting = recorded.slice(0, recorded.findIndex((e) => e.type === 'approval_requested') + 1)
const older = approveEvents as unknown as ApEvent[]
const olderWaiting = older.slice(0, older.findIndex((e) => e.type === 'approval_requested') + 1)
const attemptIds = waiting.filter((e) => e.type === 'attempt_started').map((e) => e.attempt_id!)
const summaryOf = (attemptId: string) => waiting.find((e) => e.type === 'attempt_diff' && e.attempt_id === attemptId && !e.payload.path)!
const withoutSummary = (attemptId: string) => waiting.filter((e) => e !== summaryOf(attemptId))

function diffEvent(attemptId: string, sequence: number, payload: Record<string, unknown>): ApEvent {
  return { ...summaryOf(attemptId), sequence, payload }
}

function panel(events: ApEvent[], locale: 'en' | 'pl' = 'en') {
  return renderToStaticMarkup(
    <I18nProvider locale={locale}>
      <NodePanel run={reduceAll(events)} nodeId="approve" kind="human" upstream={['work']} />
    </I18nProvider>,
  )
}

describe('attempt diff in the reducer', () => {
  it('[F2.10-AC3] keeps each attempt_diff on its own attempt, with the summary apart from the files', () => {
    const work = nodeView(reduceAll(waiting), 'work')
    expect(work.attempts.map((a) => a.diff?.files.map((f) => f.path))).toEqual([
      ['outside.go', 'src/a.go'],
      ['outside.go', 'src/b.go', 'src/logo.bin'],
    ])
    expect(work.attempts[1]!.diff!.summary).toEqual({ files: 3, omittedFiles: 0, addedLines: 4, deletedLines: 1, diagnosticCode: undefined })
    const logo = work.attempts[1]!.diff!.files[2]!
    expect(logo).toMatchObject({ change: 'added', binary: true, omittedReason: 'binary', patch: undefined })
  })

  it('[F2.10-AC3] leaves a stream without attempt_diff (schema before 12 or recording off) as not recorded', () => {
    for (const a of nodeView(reduceAll(olderWaiting), 'flaky').attempts) expect(a.diff).toBeUndefined()
  })

  it('[F2.10-AC3] ignores a diff whose attempt is unknown instead of attaching it to another attempt', () => {
    const stray = { ...diffEvent(attemptIds[0]!, 1000, { path: 'x.go', change: 'added', patch: '+x\n' }), attempt_id: 'no-such-attempt' }
    const work = nodeView(reduceAll([...waiting, stray]), 'work')
    expect(work.attempts.flatMap((a) => a.diff?.files.map((f) => f.path) ?? [])).not.toContain('x.go')
  })

  it('keeps attempt_diff out of the EventLog rows, like value_recorded', () => {
    expect(reduceAll(waiting).tail.some((r) => r.type === 'attempt_diff')).toBe(false)
  })
})

describe('attempt diff in the approval context', () => {
  it('[F2.10-AC3] shows the diff of the attempt being approved, never one of an earlier, rejected attempt', () => {
    const [u] = approvalContext(reduceAll(waiting), ['work'])
    expect(u!.check?.verdict).toBe('green')
    expect(u!.diff!.files.map((f) => f.path)).toEqual(['outside.go', 'src/b.go', 'src/logo.bin'])
    expect(u!.diff!.complete).toBe(true)
    expect(u!.diff!.moreFiles).toBe(0)
    expect(u!.files).toEqual(['outside.go', 'src/a.go', 'src/b.go', 'src/logo.bin'])
  })

  it('[F2.10-AC3] has no diff when the last attempt recorded none, even if an earlier one did', () => {
    const withoutSecond = waiting.filter((e) => !(e.type === 'attempt_diff' && e.attempt_id === attemptIds[1]))
    expect(approvalContext(reduceAll(withoutSecond), ['work'])[0]!.diff).toBeUndefined()
  })

  it('[F2.10-AC3] bounds the listed files and counts the rest with the files the engine did not list', () => {
    const last = attemptIds[1]!
    const extra = Array.from({ length: MAX_CONTEXT_FILES }, (_, i) => diffEvent(last, 900 + i, { path: `src/z${String(i).padStart(2, '0')}.go`, change: 'added', patch: '+z\n', added_lines: 1 }))
    const summary = diffEvent(last, 999, { files: 13, omitted_files: 4 })
    const events = [...withoutSummary(last).slice(0, -1), ...extra, summary, waiting[waiting.length - 1]!]
    const [u] = approvalContext(reduceAll(events), ['work'])
    expect(u!.diff!.files).toHaveLength(MAX_CONTEXT_FILES)
    expect(u!.diff!.moreFiles).toBe(3 + 4)
  })

  it('[F2.10-AC3] counts files beyond the view cap among the hidden files', () => {
    const last = attemptIds[1]!
    const listed = nodeView(reduceAll(withoutSummary(last)), 'work').attempts[1]!.diff!.files.length
    const overflow = MAX_DIFF_FILES - listed + 5
    const extra = Array.from({ length: overflow }, (_, i) => diffEvent(last, 2000 + i, { path: `src/y${String(i).padStart(4, '0')}.go`, change: 'added' }))
    const summary = diffEvent(last, 9999, { files: listed + overflow + 2, omitted_files: 2 })
    const events = [...withoutSummary(last).slice(0, -1), ...extra, summary, waiting[waiting.length - 1]!]
    const run = reduceAll(events)
    expect(nodeView(run, 'work').attempts[1]!.diff!.files).toHaveLength(MAX_DIFF_FILES)
    expect(approvalContext(run, ['work'])[0]!.diff!.moreFiles).toBe(MAX_DIFF_FILES - MAX_CONTEXT_FILES + 5 + 2)
  })

  it('[F2.10-AC3] marks a diff without its summary as partial and carries a capture diagnostic', () => {
    expect(approvalContext(reduceAll(withoutSummary(attemptIds[1]!)), ['work'])[0]!.diff!.complete).toBe(false)
    const broken = waiting.map((e) => (e === summaryOf(attemptIds[1]!) ? { ...e, payload: { omitted_reason: 'unreadable', diagnostic_code: 'E_DIFF_GIT_FAILED' } } : e))
    expect(approvalContext(reduceAll(broken), ['work'])[0]!.diff!.diagnosticCode).toBe('E_DIFF_GIT_FAILED')
  })
})

describe('attempt diff in the approval panel', () => {
  it('[F2.10-AC3] shows the patch of each file and why a file has none, in both languages', () => {
    for (const locale of ['en', 'pl'] as const) {
      const html = panel(waiting, locale)
      const m = locale === 'en' ? en : pl
      expect(html).toContain('data-testid="approval-diff"')
      expect(html).toContain(m['approval.context.diff'])
      expect(html.match(/data-testid="diff-file"/g)).toHaveLength(3)
      expect(html).toContain('+package b')
      expect(html).toContain(m['diff.omitted.binary'])
      expect(html).toContain(m['diff.change.added'])
      expect(html).not.toContain('+package a')
    }
  })

  it('[F2.10-AC3] says "not recorded" instead of showing an empty diff', () => {
    for (const locale of ['en', 'pl'] as const) {
      const html = renderToStaticMarkup(
        <I18nProvider locale={locale}>
          <NodePanel run={reduceAll(olderWaiting)} nodeId="approve" kind="human" upstream={['flaky']} />
        </I18nProvider>,
      )
      expect(html).toContain((locale === 'en' ? en : pl)['approval.context.noDiff'])
      expect(html).not.toContain('data-testid="diff-files"')
    }
  })

  it('[F2.10-AC3] renders patch text as text, never as markup', () => {
    const hostile = diffEvent(attemptIds[1]!, 950, { path: 'src/x.html', change: 'added', patch: '+<img src=x onerror=alert(1)>\n', added_lines: 1 })
    const events = [...withoutSummary(attemptIds[1]!).slice(0, -1), hostile, summaryOf(attemptIds[1]!), waiting[waiting.length - 1]!].map((e, i) => ({ ...e, sequence: i + 1 }))
    const html = panel(events)
    expect(html).toContain('+&lt;img src=x onerror=alert(1)&gt;')
    expect(html).not.toContain('<img')
  })

  it('shows a value outside the closed vocabularies as it came instead of dropping the file', () => {
    const odd = diffEvent(attemptIds[1]!, 950, { path: 'src/odd', change: 'renamed', omitted_reason: 'quarantined' })
    const events = [...withoutSummary(attemptIds[1]!).slice(0, -1), odd, summaryOf(attemptIds[1]!), waiting[waiting.length - 1]!].map((e, i) => ({ ...e, sequence: i + 1 }))
    const html = panel(events)
    expect(html).toContain('renamed')
    expect(html).toContain('quarantined')
  })

  it('classifies patch lines for display', () => {
    expect(['@@ -1 +1 @@', '+a', '-b', ' c', '\\ No newline at end of file'].map(lineKind)).toEqual(['hunk', 'add', 'del', 'ctx', 'ctx'])
  })
})
