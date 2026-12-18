import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import diffEvents from './fixtures/agent-diff-approval.json'
import approveEvents from './fixtures/demo-approve.json'
import { AttemptCompare } from '../src/AttemptCompare'
import { compareModel, defaultPair } from '../src/compare'
import { I18nProvider } from '../src/i18n/context'
import { en } from '../src/i18n/en'
import { pl } from '../src/i18n/pl'
import { nodeView, reduceAll, type NodeView, type RunView } from '../src/reducer'
import type { ApEvent } from '../src/types'

// agent-diff-approval.json is engine output (internal/runtime/desktop_diff_fixture_test.go): loop
// Agent "work" recorded with diffs, red then green. Attempt 1 edits outside.go and src/a.go; attempt 2
// restores outside.go and adds src/b.go and the binary src/logo.bin.
const recorded = diffEvents as unknown as ApEvent[]
const older = approveEvents as unknown as ApEvent[]
const attemptIds = recorded.filter((e) => e.type === 'attempt_started').map((e) => e.attempt_id!)
const summaryOf = (attemptId: string) => recorded.find((e) => e.type === 'attempt_diff' && e.attempt_id === attemptId && !e.payload.path)!

function render(run: RunView, node: NodeView, from: string, to: string, locale: 'en' | 'pl' = 'en') {
  return renderToStaticMarkup(
    <I18nProvider locale={locale}>
      <AttemptCompare run={run} node={node} kind="agent" from={from} to={to} onChange={() => undefined} />
    </I18nProvider>,
  )
}

function open(events: ApEvent[], locale: 'en' | 'pl' = 'en') {
  const run = reduceAll(events)
  const node = nodeView(run, 'work')
  const pair = defaultPair(node)!
  return { run, node, pair, html: render(run, node, pair.from, pair.to, locale) }
}

describe('recorded diff in Attempt Compare', () => {
  it('[F2.8b-AC1] shows the recorded patches of both attempts, file by file', () => {
    const { html } = open(recorded)
    expect(html).toContain('data-testid="cmp-diff"')
    expect(html).toContain('data-testid="cmp-diff-from"')
    expect(html).toContain('data-testid="cmp-diff-to"')
    for (const path of ['outside.go', 'src/a.go', 'src/b.go', 'src/logo.bin']) expect(html).toContain(path)
    expect(html).toContain('data-testid="diff-patch"')
    expect(html).not.toContain('data-testid="cmp-no-contents"')
    // The files row still marks src/b.go as new in attempt 2 (the "not in attempt 1" badge).
    expect(html).toContain('not in attempt 1')
  })

  it('[F2.8b-AC1] groups the recorded entries per file, with the new and outside-scope badges in the diff panel', () => {
    const { run, node, pair, html } = open(recorded)
    const m = compareModel(run, node, pair.from, pair.to, 'agent')!
    const row = (path: string) => m.diffRows.find((r) => r.path === path)!
    expect(m.diffRows.map((r) => r.path)).toEqual(['outside.go', 'src/a.go', 'src/b.go', 'src/logo.bin'])
    // Attempt 1 recorded src/a.go; attempt 2's complete recording does not list it: unchanged.
    expect(row('src/a.go').entries.map((e) => [e.attempt, e.state])).toEqual([[1, 'recorded'], [2, 'unchanged']])
    expect(row('src/b.go').entries.map((e) => [e.attempt, e.state])).toEqual([[1, 'unchanged'], [2, 'recorded']])
    expect(row('src/b.go').notIn).toEqual([1])
    expect(row('outside.go').outsideScope).toBe(true)
    const panel = html.slice(html.indexOf('data-testid="cmp-diff"'))
    expect(panel).toContain('data-testid="cmp-diff-row"')
    expect(panel).toContain('not in attempt 1')
    expect(panel).toContain('outside allowed scope')
  })

  it('[F2.8b-AC1] never reads a partial recording as "no change": the path is not listed, not unchanged', () => {
    const noSummary = recorded.filter((e) => e !== summaryOf(attemptIds[1]!))
    const { run, node, pair } = open(noSummary)
    const m = compareModel(run, node, pair.from, pair.to, 'agent')!
    expect(m.diffRows.find((r) => r.path === 'src/a.go')!.entries[1]!.state).toBe('not_listed')
    const flagged = recorded.map((e) => (e === summaryOf(attemptIds[1]!) ? { ...e, payload: { ...e.payload, diagnostic_code: 'E_DIFF_TIMEOUT' } } : e))
    const m2 = open(flagged)
    expect(compareModel(m2.run, m2.node, m2.pair.from, m2.pair.to, 'agent')!.diffRows.find((r) => r.path === 'src/a.go')!.entries[1]!.state).toBe('not_listed')
    expect(m2.html).toContain(en['compare.diffNotListed'])
  })

  it('[F2.8b-AC1] says the To patch is the change from the From result for consecutive attempts', () => {
    expect(open(recorded).html).toContain('Attempt 2 ran right after attempt 1')
  })

  it('[F2.8b-AC2] shows an attempt without attempt_diff as not recorded, never as an empty diff', () => {
    const events = recorded.filter((e) => !(e.type === 'attempt_diff' && e.attempt_id === attemptIds[0]))
    const { html } = open(events)
    const fromSection = html.slice(html.indexOf('data-testid="cmp-diff-from"'), html.indexOf('data-testid="cmp-diff-to"'))
    expect(fromSection).toContain(en['compare.diffNotRecorded.not_recorded'])
    expect(en['compare.diffNotRecorded.not_recorded']).toMatch(/^Not recorded:/)
    expect(pl['compare.diffNotRecorded.not_recorded']).toMatch(/^Nie zarejestrowano:/)
    expect(fromSection).not.toContain(en['diff.none'])
    expect(fromSection).not.toContain('data-testid="diff-files"')
    expect(html.slice(html.indexOf('data-testid="cmp-diff-to"'))).toContain('data-testid="diff-files"')
  })

  it('[F2.8b-AC2] gives the true reason: still running, or a Shell producer', () => {
    const cut = recorded.slice(0, recorded.findIndex((e) => e.type === 'attempt_diff' && e.attempt_id === attemptIds[1]))
    const live = open(cut)
    expect(live.run.status).toBe('running')
    const to = live.html.slice(live.html.indexOf('data-testid="cmp-diff-to"'))
    expect(to).toContain(en['compare.diffNotRecorded.running'])
    expect(to).not.toContain(en['compare.diffNotRecorded.not_recorded'])
    const { run, node, pair } = open(recorded)
    const shell = compareModel(run, { ...node, attempts: node.attempts.map((a) => ({ ...a, diff: undefined })) }, pair.from, pair.to, 'shell')!
    expect(shell.from.diffMissing).toBe('shell')
  })

  it('[F2.8b-AC2] keeps the "not recorded" placeholder when neither attempt has a diff', () => {
    for (const locale of ['en', 'pl'] as const) {
      const run = reduceAll(older)
      const node = nodeView(run, 'flaky')
      const pair = defaultPair(node)!
      const html = render(run, node, pair.from, pair.to, locale)
      expect(html).toContain('data-testid="cmp-no-contents"')
      expect(html).toContain((locale === 'en' ? en : pl)['compare.noContents'])
      expect(html).not.toContain('data-testid="cmp-diff"')
      expect(html).not.toContain('data-testid="diff-files"')
    }
  })

  it('[F2.8b-AC2] points to the recording setting only when recording was off, not for a Shell node', () => {
    const run = reduceAll(older)
    const node = nodeView(run, 'flaky')
    const pair = defaultPair(node)!
    const shell = renderToStaticMarkup(
      <I18nProvider locale="en">
        <AttemptCompare run={run} node={node} kind="shell" from={pair.from} to={pair.to} onChange={() => undefined} />
      </I18nProvider>,
    )
    expect(shell).toContain(en['compare.noContents'])
    expect(shell).not.toContain(en['compare.noContentsSetting'])
    expect(render(run, node, pair.from, pair.to)).toContain(en['compare.noContentsSetting'])
  })

  it('[F2.8b-AC1] renders a patch as text, never as markup', () => {
    const hostile: ApEvent = { ...summaryOf(attemptIds[1]!), sequence: 9000, payload: { path: 'x.html', change: 'added', patch: '+<img src=x onerror=alert(1)>\n', added_lines: 1 } }
    const { html } = open([...recorded, hostile])
    expect(html).toContain('+&lt;img src=x onerror=alert(1)&gt;')
    expect(html).not.toContain('<img')
  })

  it('[F2.8b-AC3] shows a capture diagnostic as an incomplete recording; Git unavailable says diffs are not available here', () => {
    const withCode = (code: string) => recorded.map((e) => (e === summaryOf(attemptIds[1]!) ? { ...e, payload: { ...e.payload, diagnostic_code: code } } : e))
    expect(open(withCode('E_DIFF_TIMEOUT')).html).toContain('Recording of this diff was incomplete (E_DIFF_TIMEOUT)')
    for (const locale of ['en', 'pl'] as const) {
      const html = open(withCode('E_DIFF_GIT_UNAVAILABLE'), locale).html
      expect(html).toContain((locale === 'en' ? en : pl)['diff.diagnostic.gitUnavailable'])
      expect(html).not.toContain('incomplete (E_DIFF_GIT_UNAVAILABLE)')
    }
  })

  it('[F2.8b-AC1] swapping From and To swaps the diffs; the same attempt on both sides shows the same diff', () => {
    const { run, node, pair } = open(recorded)
    const m = compareModel(run, node, pair.from, pair.to, 'agent')!
    const swapped = compareModel(run, node, pair.to, pair.from, 'agent')!
    expect(swapped.from.diff).toEqual(m.to.diff)
    expect(swapped.to.diff).toEqual(m.from.diff)
    expect(m.from.diff?.files.map((f) => f.path)).toEqual(['outside.go', 'src/a.go'])
    expect(m.to.diff?.files.map((f) => f.path)).toEqual(['outside.go', 'src/b.go', 'src/logo.bin'])
    expect(swapped.diffRows.find((r) => r.path === 'src/a.go')!.entries.map((e) => e.attempt)).toEqual([2, 1])
    expect(m.diffRows.find((r) => r.path === 'src/a.go')!.entries.map((e) => e.attempt)).toEqual([1, 2])
    expect(render(run, node, pair.to, pair.from)).toContain('data-testid="cmp-diff-row"')
    const same = compareModel(run, node, pair.to, pair.to, 'agent')!
    expect(same.from.diff).toEqual(same.to.diff)
    expect(same.between).toEqual([])
  })

  it('[F2.8b-AC1] lists the patches of in-between attempts instead of composing them', () => {
    const run = reduceAll(recorded)
    const node = nodeView(run, 'work')
    const [first, last] = [node.attempts[0]!, node.attempts[1]!]
    const mid = { ...last, id: 'mid', number: 2, diff: { files: [{ path: 'mid.go', change: 'added', binary: false, redacted: false, truncated: false, addedLines: 1, deletedLines: 0, patch: '+mid\n' }], summary: { files: 1, omittedFiles: 0, addedLines: 1, deletedLines: 0 } } }
    const three: NodeView = { ...node, attempts: [first, mid, { ...last, number: 3 }] }
    const m = compareModel(run, three, first.id, last.id, 'agent')!
    expect(m.between.map((x) => x.attempt.id)).toEqual(['mid'])
    const html = render(run, three, first.id, last.id)
    expect(html).toContain('mid.go')
    expect(html).toContain(en['compare.diffBetweenNote'])
    expect(html).not.toContain('ran right after')
    const back = compareModel(run, three, last.id, first.id, 'agent')!
    expect(back.between.map((x) => x.attempt.id)).toEqual(['mid'])
  })
})
