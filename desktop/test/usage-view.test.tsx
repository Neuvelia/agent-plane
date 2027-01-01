import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { LiveAttempt } from '../src/inspector/Detail'
import { steps } from '../src/inspector/model'
import { AttemptUsage, NodeUsageSection } from '../src/inspector/UsageSection'
import { RunTokens } from '../src/usageView'
import { attemptMarkup, stepMarkup } from './inspectorHarness'
import { graph, run } from './usageRuns'

// The icons draw nothing these tests read.
vi.mock('../src/ui/icons', () => ({ Icon: () => null }))

const used = { input_tokens: 1200, output_tokens: 0, provider_cost: '0.0125', currency: 'USD' }
const text = (markup: string) => markup.replace(/<[^>]+>/g, '|').replace(/\|+/g, '|')

describe('usage in the run inspector [F3.10a-AC3]', () => {
  it('shows one attempt with what it recorded, and labels the cost', () => {
    const shown = text(renderToStaticMarkup(<AttemptUsage usage={run([{ usage: used }]).nodes.work!.attempts[0]!.usage} />))
    expect(shown).toContain('|Input tokens|1,200|')
    expect(shown).toContain('|Output tokens|0|')
    expect(shown).toContain('|Cost|0.0125 USD|')
    expect(shown).toContain('not a bill')
  })

  it('shows what a partly reported attempt leaves out as unknown, not 0', () => {
    const view = run([{ usage: { input_tokens: 1200 } }])
    const shown = text(renderToStaticMarkup(<AttemptUsage usage={view.nodes.work!.attempts[0]!.usage} />))
    expect(shown).toContain('|Input tokens|1,200|Output tokens|unknown|Cost|unknown|')
  })

  it('shows node totals, each call and what is incomplete', () => {
    const shown = text(renderToStaticMarkup(<NodeUsageSection node={run([{ usage: used }, {}]).nodes.work!} graph={graph} />))
    expect(shown).toContain('|Input tokens|1,200|incomplete|')
    expect(shown).toContain('|Cost|0.0125 USD|incomplete|')
    expect(shown).toContain('|Attempt 2|input unknown, output unknown, cost unknown|')
    expect(shown).toContain('leaves out a call with unknown usage')
  })

  it('says that costs are not added rather than showing a sum', () => {
    const view = run([{ usage: used }, { usage: { ...used, currency: 'EUR' } }])
    const shown = text(renderToStaticMarkup(<NodeUsageSection node={view.nodes.work!} graph={graph} />))
    expect(shown).toContain('|Cost|not added|')
    expect(shown).toContain('one node run, one adapter and one currency')
  })

  it('names a call made before a resume', () => {
    const view = run([{ usage: used, nodeRun: 'r1' }, { usage: used, nodeRun: 'r2' }])
    const shown = text(renderToStaticMarkup(<NodeUsageSection node={view.nodes.work!} graph={graph} />))
    expect(shown).toContain('|Attempt 1 (before a resume)|')
    expect(shown).toContain('|Attempt 2|input 1,200')
  })

  it('marks costs that are not added and leave out a call as incomplete', () => {
    const view = run([{ usage: used }, { usage: { ...used, currency: 'EUR' } }, {}])
    const shown = text(renderToStaticMarkup(<NodeUsageSection node={view.nodes.work!} graph={graph} />))
    expect(shown).toContain('|Cost|not added|incomplete|')
  })

  it('gives the run two token figures, incomplete or unknown', () => {
    const partial = text(renderToStaticMarkup(<RunTokens run={run([{ usage: used }, {}])} graph={graph} />))
    expect(partial).toMatch(/Input tokens\|1,200\|.*incomplete\|.*Output tokens\|0\|/)
    const unknown = text(renderToStaticMarkup(<RunTokens run={run([{}])} graph={graph} />))
    expect(unknown).toMatch(/Input tokens\|unknown\|/)
    expect(unknown).not.toContain('incomplete|')
  })
})

describe('the inspector detail [F3.10a-AC3]', () => {
  it('puts the usage of the chosen attempt and of the step in their details', () => {
    const view = run([{ usage: used }, {}])
    expect(text(attemptMarkup(view, graph, 'work', 1))).toContain('|Cost|0.0125 USD|')
    expect(text(stepMarkup(view, graph, 'work'))).toContain('|Input tokens|1,200|incomplete|')
  })

  it('shows the recorded usage of an attempt while it runs and when the graph gives no type', () => {
    const view = run([{ usage: used }])
    const attempt = view.nodes.work!.attempts[0]!
    const step = steps(view, graph).find((s) => s.id === 'work')!
    expect(renderToStaticMarkup(<LiveAttempt run={view} step={step} attempt={attempt} kind="agent" />)).toContain('ri-usage')
    expect(attemptMarkup(view, { nodes: [], edges: [] }, 'work', 1)).toContain('ri-usage')
  })

  it('has no usage section for an attempt or a step that reported nothing', () => {
    // A report whose every member is out of bounds holds no number either.
    const view = run([{}, { usage: { input_tokens: -1 } }])
    expect(attemptMarkup(view, graph, 'work', 1)).not.toContain('ri-usage')
    expect(attemptMarkup(view, graph, 'work', 2)).not.toContain('ri-usage')
    expect(stepMarkup(view, graph, 'work')).not.toContain('ri-usage')
    const step = steps(view, graph).find((s) => s.id === 'work')!
    expect(renderToStaticMarkup(<LiveAttempt run={view} step={step} attempt={view.nodes.work!.attempts[0]!} kind="agent" />)).not.toContain('ri-usage')
  })

  it('shows a partly reported attempt with unknown for the rest, a reported 0 included', () => {
    const view = run([{ usage: { output_tokens: 0 } }, {}])
    expect(text(attemptMarkup(view, graph, 'work', 1))).toContain('|Input tokens|unknown|Output tokens|0|Cost|unknown|')
    expect(attemptMarkup(view, graph, 'work', 2)).not.toContain('ri-usage')
  })

  it('shows no usage for a step that is not an Agent', () => {
    const shell = { nodes: [{ id: 'work', type: 'shell', max_attempts: 3 }], edges: [] }
    expect(attemptMarkup(run([{}]), shell, 'work', 1)).not.toContain('ri-usage')
    expect(stepMarkup(run([{}]), shell, 'work')).not.toContain('ri-usage')
  })
})
