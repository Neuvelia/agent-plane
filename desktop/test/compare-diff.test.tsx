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

  it('[F2.8b-AC1] says the To patch is the change from the From result for consecutive attempts', () => {
    expect(open(recorded).html).toContain('Attempt 2 ran right after attempt 1')
  })

  it('[F2.8b-AC2] shows an attempt without attempt_diff as not recorded, never as an empty diff', () => {
    const events = recorded.filter((e) => !(e.type === 'attempt_diff' && e.attempt_id === attemptIds[0]))
    const { html } = open(events)
    const fromSection = html.slice(html.indexOf('data-testid="cmp-diff-from"'), html.indexOf('data-testid="cmp-diff-to"'))
    expect(fromSection).toContain(en['compare.diffNotRecorded'])
    expect(fromSection).not.toContain('data-testid="diff-files"')
    expect(html.slice(html.indexOf('data-testid="cmp-diff-to"'))).toContain('data-testid="diff-files"')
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

  it('[F2.8b-AC1] renders a patch as text, never as markup', () => {
    const hostile: ApEvent = { ...summaryOf(attemptIds[1]!), sequence: 9000, payload: { path: 'x.html', change: 'added', patch: '+<img src=x onerror=alert(1)>\n', added_lines: 1 } }
    const { html } = open([...recorded, hostile])
    expect(html).toContain('+&lt;img src=x onerror=alert(1)&gt;')
    expect(html).not.toContain('<img')
  })

  it('[F2.8b-AC3] shows a capture diagnostic as an incomplete recording and an unknown omitted reason raw', () => {
    const withCode = recorded.map((e) => (e === summaryOf(attemptIds[1]!) ? { ...e, payload: { ...e.payload, diagnostic_code: 'E_DIFF_TIMEOUT' } } : e))
    expect(open(withCode).html).toContain('Recording of this diff was incomplete (E_DIFF_TIMEOUT)')
    const odd: ApEvent = { ...summaryOf(attemptIds[1]!), sequence: 9000, payload: { path: 'src/odd', change: 'renamed', omitted_reason: 'quarantined' } }
    const html = open([...recorded, odd]).html
    expect(html).toContain('renamed')
    expect(html).toContain('quarantined')
  })

  it('[F2.8b-AC1] swapping From and To swaps the diffs; the same attempt on both sides shows the same diff', () => {
    const { run, node, pair } = open(recorded)
    const m = compareModel(run, node, pair.from, pair.to, 'agent')!
    const swapped = compareModel(run, node, pair.to, pair.from, 'agent')!
    expect(swapped.from.diff).toEqual(m.to.diff)
    expect(swapped.to.diff).toEqual(m.from.diff)
    expect(m.from.diff?.files.map((f) => f.path)).toEqual(['outside.go', 'src/a.go'])
    expect(m.to.diff?.files.map((f) => f.path)).toEqual(['outside.go', 'src/b.go', 'src/logo.bin'])
    const html = render(run, node, pair.to, pair.from)
    const panel = html.slice(html.indexOf('data-testid="cmp-diff"'))
    expect(panel.indexOf('src/b.go')).toBeLessThan(panel.indexOf('src/a.go'))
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
