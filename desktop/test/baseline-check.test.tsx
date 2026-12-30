import { describe, expect, it } from 'vitest'
import { readBaselineCheck } from '../src/baselineCheck'
import { steps, verdict } from '../src/inspector/model'
import { initialRun, reduce, reduceAll } from '../src/reducer'
import { fixIssueBaselineBroken, fixIssueBaselineRed, fixIssueFailed, fixIssueGraph, withBaseline } from '../src/storybook/fixtures'
import { attemptMarkup, stepMarkup } from './inspectorHarness'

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

describe('the golden proof in baseline_check (F1.4c, schema 28)', () => {
  const unproven = { classification: 'check_unproven', exit_code: 3, reason: 'the golden patch does not turn the check green: check exited 3' }
  const withGolden = (golden: unknown) => reduceAll(withBaseline(fixIssueFailed, { classification: 'red', exit_code: 1, golden }))

  it('[F1.4c-AC4] shows a proof that stopped the step, in the log and the inspector', () => {
    const run = withGolden(unproven)
    expect(run.nodes.implement!.baseline!.golden).toEqual({ classification: 'check_unproven', exitCode: 3, reason: unproven.reason })
    expect(run.tail.find((row) => row.type === 'baseline_check')).toMatchObject({ detail: 'check_unproven', kind: 'failed' })
    const html = stepMarkup(run, fixIssueGraph, 'implement').match(section)![0]
    for (const text of ['failed before any change', 'did not pass with the golden patch', 'Exit code 3', unproven.reason]) expect(html).toContain(text)
  })

  it('keeps a proven check a red baseline that is no failure', () => {
    const run = withGolden({ classification: 'green', exit_code: 0 })
    const row = run.tail.find((r) => r.type === 'baseline_check')!
    expect(row.detail).toBe('red')
    expect(row.kind).toBeUndefined()
    expect(stepMarkup(run, fixIssueGraph, 'implement')).toContain('With the golden patch the check passed')
  })

  it('says why a patch could not be used, with no exit code of its own', () => {
    const run = withGolden({ classification: 'golden_broken', reason: 'golden patch: git could not apply it' })
    expect(run.nodes.implement!.baseline!.golden).toEqual({ classification: 'golden_broken', reason: 'golden patch: git could not apply it' })
  })

  it('drops a golden result outside the closed set, as a log of schema 27 has none', () => {
    for (const golden of [undefined, null, 'green', { classification: 'proven' }]) {
      expect(readBaselineCheck({ classification: 'red', golden })).toEqual({ classification: 'red' })
    }
  })
})

describe('baseline_check in the run inspector (F1.4c)', () => {
  it('shows classification, exit code and reason', () => {
    const broken = reduceAll(fixIssueBaselineBroken)
    const en = stepMarkup(broken, fixIssueGraph, 'implement')
    for (const text of ['Check before attempt 1', 'no attempt started', 'check_broken', 'Exit code 127', reason]) expect(en).toContain(text)
  })

  it('shows a red baseline of a loop that ran', () => {
    const html = stepMarkup(reduceAll(fixIssueBaselineRed), fixIssueGraph, 'implement')
    expect(html).toContain('failed before any change, as the loop requires')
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

// F1.4b (ADR-0042, amendment 2026-12-30): the check of an attempt that exits 126
// or 127 is check_broken, with no baseline_check.
describe('check_broken on an attempt (F1.4b)', () => {
  // The recorded run with its third, last attempt ending on a check that cannot run.
  const last = fixIssueFailed.filter((e) => e.type === 'gate_check').at(-1)!
  const events = fixIssueFailed.map((e) => {
    if (e.type === 'attempt_finished' && e.attempt_id === last.attempt_id) return { ...e, payload: { ...e.payload, outcome: 'execution_error' } }
    if (e.node_id === last.node_id && e.type === 'node_finished') return { ...e, payload: { ...e.payload, failure_kind: 'check_broken', diagnostic_codes: [] } }
    return e
  })
  const run = reduceAll(events)

  it('[F1.4b-AC10] says the check could not run instead of an exhausted budget', () => {
    const step = steps(run, fixIssueGraph).find((s) => s.id === 'implement')!
    expect(step.exhausted).toBe(false)
    expect(run.nodes.implement!.baseline).toBeUndefined()
    const shown = verdict(run, steps(run, fixIssueGraph), false)
    expect(shown.title.key).toBe('ri.verdict.nodeFailed')
    expect(shown.why?.key).toBe('ri.verdict.checkBroken')
  })

  it('[F1.4b-AC10] shows the feedback as not sent', () => {
    const html = attemptMarkup(run, fixIssueGraph, 'implement', 3)
    expect(html).toContain('Feedback that was not sent')
    expect(html).not.toContain('no attempts left')
  })
})

// A resume reruns the baseline in a new node run; the interrupted run's attempts stay listed.
describe('a broken baseline after a resume (F1.4b)', () => {
  const cut = fixIssueFailed.slice(0, fixIssueFailed.findIndex((e) => e.type === 'attempt_finished') + 1)
  const after = (offset: number, type: string, payload: Record<string, unknown>) => {
    const from = cut.at(-1)!
    return { ...from, type, payload, sequence: from.sequence + offset, node_id: 'implement', node_run_id: 'resumed-node-run', attempt_id: undefined }
  }
  const run = reduceAll([
    ...cut,
    after(1, 'run_resumed', { waiting: [] }),
    after(2, 'node_started', {}),
    after(3, 'baseline_check', { classification: 'check_broken', exit_code: 127, reason }),
    after(4, 'node_finished', { status: 'failed', failure_kind: 'check_broken' }),
    after(5, 'run_finished', { status: 'failed' }),
  ])

  it('[F1.4b-AC10] does not explain it with an attempt of the interrupted node run', () => {
    expect(run.nodes.implement!.attempts).toHaveLength(1)
    const shown = verdict(run, steps(run, fixIssueGraph), false)
    expect(shown.title.key).toBe('ri.verdict.nodeFailed')
    expect(shown.why?.key).toBe('ri.verdict.reason')
    expect(shown.code).toBe('check_broken')
  })
})
