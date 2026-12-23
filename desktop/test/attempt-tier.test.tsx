// @vitest-environment jsdom
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { readAttemptTier } from '../src/attemptTier'
import { I18nProvider } from '../src/i18n/context'
import { InspectorBody } from '../src/inspector/Body'
import { initialRun, reduce, reduceAll, type RunView } from '../src/reducer'
import { fixIssueFailed, fixIssueGraph, fixIssueTiers, fixIssueTiersRunning, withTiers } from '../src/storybook/fixtures'

// F1.6b: the tier, adapter and escalation reason of attempt_started (event schema 22)
// in the run view and under the attempt heading of the run inspector.

function body(run: RunView, locale: 'en' | 'pl' = 'en'): HTMLElement {
  const host = document.createElement('div')
  host.innerHTML = renderToStaticMarkup(
    <I18nProvider locale={locale}>
      <InspectorBody run={run} graph={fixIssueGraph} yaml="" lost={false} />
    </I18nProvider>,
  )
  return host
}
const tierLine = (host: HTMLElement) => host.querySelector('[data-testid="ri-tier"]')

describe('attempt tier in the run view (F1.6b)', () => {
  const expected = [
    { tier: 1, adapter: 'codex' },
    { tier: 1, adapter: 'codex' },
    { tier: 2, adapter: 'claude', escalation: 'tier_exhausted' },
  ]

  it('keeps the recorded facts per attempt, live and after a refresh that replays the stored events', () => {
    const live = fixIssueTiers.reduce(reduce, initialRun())
    expect(live.nodes.implement!.attempts.map((a) => a.tier)).toEqual(expected)
    const refreshed = reduceAll(fixIssueTiers)
    expect(refreshed).toEqual(live)
    expect(fixIssueTiers.reduce(reduce, refreshed)).toBe(refreshed)
  })

  it('has no tier for a loop without tiers', () => {
    expect(reduceAll(fixIssueFailed).nodes.implement!.attempts.map((a) => a.tier)).toEqual([undefined, undefined, undefined])
  })

  it('reads a malformed record as no tier and drops an unknown escalation reason', () => {
    for (const p of [{}, { tier: 0, adapter: 'codex' }, { tier: 1.5, adapter: 'codex' }, { tier: '1', adapter: 'codex' }, { tier: 1 }, { tier: 1, adapter: ' ' }, { tier: 1, adapter: {} }, { adapter: 'codex', escalation_reason: 'tier_exhausted' }]) expect(readAttemptTier(p), JSON.stringify(p)).toBeUndefined()
    for (const escalation_reason of ['other', 7, null]) expect(readAttemptTier({ tier: 2, adapter: 'claude', escalation_reason })).toEqual({ tier: 2, adapter: 'claude' })
  })
})

describe('attempt tier in the run inspector (F1.6b)', () => {
  const identical = withTiers(fixIssueFailed, [{ tier: 1, adapter: 'codex' }, { tier: 1, adapter: 'codex' }, { tier: 2, adapter: 'claude', escalation_reason: 'identical_evidence' }])

  it('shows tier, adapter and why the loop moved there, in EN and PL', () => {
    expect(tierLine(body(reduceAll(fixIssueTiers)))!.textContent).toBe('Tier 2, adapter claude · moved here because the previous tier used all its attempts')
    expect(tierLine(body(reduceAll(fixIssueTiers), 'pl'))!.textContent).toBe('Poziom 2, adapter claude · przejście tutaj, bo poprzedni poziom wykorzystał wszystkie swoje próby')
    expect(tierLine(body(reduceAll(identical)))!.textContent).toBe('Tier 2, adapter claude · moved here early because the check failed twice in a row with the same reason and evidence')
    expect(tierLine(body(reduceAll(identical), 'pl'))!.textContent).toBe('Poziom 2, adapter claude · wcześniejsze przejście tutaj, bo sprawdzenie nie przeszło dwa razy z rzędu z tym samym powodem i dowodem')
  })

  it('shows them on a running attempt', () => {
    expect(body(reduceAll(fixIssueTiersRunning)).querySelector('[data-live="true"] [data-testid="ri-tier"]')!.textContent).toMatch(/^Tier 2, adapter claude · moved here/)
  })

  it('names no reason on an attempt that did not escalate', () => {
    const stay = withTiers(fixIssueFailed, [1, 1, 1].map((tier) => ({ tier, adapter: 'codex' })))
    expect(tierLine(body(reduceAll(stay)))!.textContent).toBe('Tier 1, adapter codex')
  })

  it('adds nothing for a loop without tiers: the only difference is the line itself', () => {
    const tiered = body(reduceAll(fixIssueTiers))
    const plain = body(reduceAll(fixIssueFailed))
    expect(tierLine(plain)).toBeNull()
    tierLine(tiered)!.remove()
    expect(tiered.innerHTML).toBe(plain.innerHTML)
  })

  it('renders an adapter name as text, with hidden direction marks visible', () => {
    const hostile = withTiers(fixIssueFailed, [1, 1, 1].map((tier) => ({ tier, adapter: '<img src=x>\u202E{tier}' })))
    const line = tierLine(body(reduceAll(hostile)))!
    expect(line.children).toHaveLength(0)
    expect(line.textContent).toContain('<img src=x>\\u202E')
  })
})
