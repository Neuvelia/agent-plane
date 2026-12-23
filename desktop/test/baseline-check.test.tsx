import { describe, expect, it } from 'vitest'
import { readBaselineCheck } from '../src/baselineCheck'
import { initialRun, reduce, reduceAll } from '../src/reducer'
import { fixIssueBaselineBroken, fixIssueBaselineRed, fixIssueFailed, fixIssueGraph, withBaseline } from '../src/storybook/fixtures'
import { stepMarkup } from './inspectorHarness'

// F1.4c (event schema 23): a loop's baseline_check has no attempt, may end the
// node before attempt 1, and is shown as text in the step's summary.

const reason = 'check exited 127: sh: t.sh: not found; a check that runs a file the change adds must test for it first'
const section = /<section[^>]*data-testid="ri-baseline".*?<\/section>/s

describe('baseline_check in the run view (F1.4c)', () => {
  it('keeps the facts on the node, live and after a replay, and counts no attempt', () => {
    const live = fixIssueBaselineBroken.reduce(reduce, initialRun())
    expect(reduceAll(fixIssueBaselineBroken)).toEqual(live)
    expect(live.nodes.implement).toMatchObject({ status: 'failed', failureKind: 'check_broken', attempts: [], baseline: { classification: 'check_broken', exitCode: 127, reason } })
    expect(live.tail.find((row) => row.type === 'baseline_check')).toMatchObject({ detail: 'check_broken', kind: 'failed', node: 'implement' })
  })

  it('does not count a red baseline as an attempt or a failure', () => {
    const run = reduceAll(fixIssueBaselineRed)
    expect(run.nodes.implement!.attempts.map((a) => a.number)).toEqual([1, 2, 3])
    expect(run.nodes.implement!.baseline).toEqual({ classification: 'red', exitCode: 1 })
    expect(run.tail.find((row) => row.type === 'baseline_check')?.kind).toBeUndefined()
  })

  it('reads an unknown classification as no baseline and drops malformed fields', () => {
    for (const classification of ['satisfied', 7, undefined]) expect(readBaselineCheck({ classification })).toBeUndefined()
    expect(readBaselineCheck({ classification: 'red', exit_code: '1', reason: {} })).toEqual({ classification: 'red' })
  })
})

describe('baseline_check in the run inspector (F1.4c)', () => {
  it('shows classification, exit code and reason in EN and PL', () => {
    const broken = reduceAll(fixIssueBaselineBroken)
    const en = stepMarkup(broken, fixIssueGraph, 'implement')
    for (const text of ['Check before attempt 1', 'no attempt started', 'check_broken', 'Exit code 127', reason]) expect(en).toContain(text)
    const pl = stepMarkup(broken, fixIssueGraph, 'implement', 'pl')
    for (const text of ['Sprawdzenie przed próbą 1', 'żadna próba się nie rozpoczęła', 'check_broken', '127', reason]) expect(pl).toContain(text)
  })

  it('shows a red baseline of a loop that ran', () => {
    const html = stepMarkup(reduceAll(fixIssueBaselineRed), fixIssueGraph, 'implement')
    expect(html).toContain('so attempt 1 could start')
    expect(html).toContain('Exit code 1')
  })

  it('shows no exit code for a check that could not start', () => {
    const run = reduceAll(withBaseline(fixIssueFailed, { classification: 'check_broken', reason: 'check could not start' }))
    const html = stepMarkup(run, fixIssueGraph, 'implement').match(section)![0]
    expect(html).toContain('check could not start')
    expect(html).not.toContain('Exit code')
  })

  it('adds nothing else, and nothing at all without the event', () => {
    const plain = stepMarkup(reduceAll(fixIssueFailed), fixIssueGraph, 'implement')
    expect(plain).not.toMatch(section)
    expect(stepMarkup(reduceAll(fixIssueBaselineRed), fixIssueGraph, 'implement').replace(section, '')).toBe(plain)
  })

  it('renders the reason as text, with hidden direction marks visible', () => {
    const run = reduceAll(withBaseline(fixIssueFailed, { classification: 'check_broken', exit_code: 126, reason: '<img src=x>\u202E{n}' }))
    const html = stepMarkup(run, fixIssueGraph, 'implement')
    expect(html).toContain('&lt;img src=x&gt;\\u202E{n}')
    expect(html).not.toContain('<img')
  })
})
