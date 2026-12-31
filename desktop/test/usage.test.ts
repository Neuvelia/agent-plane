import { describe, expect, it } from 'vitest'
import { reduceAll, type RunView } from '../src/reducer'
import type { ApEvent, GraphSummary } from '../src/types'
import { addDecimals, nodeUsage, readUsage, runUsage } from '../src/usage'
import { graph, run, type Call } from './usageRuns'

const used = (inputTokens: number, outputTokens: number, cost?: string, currency?: string): Record<string, unknown> => ({ input_tokens: inputTokens, output_tokens: outputTokens, provider_cost: cost, currency })

const work = (calls: Call[]) => nodeUsage(run(calls).nodes.work!, graph)!

describe('usage totals [F3.10a-AC3]', () => {
  it('adds known tokens and keeps a reported 0', () => {
    const usage = work([{ usage: used(10, 3) }, { usage: used(0, 0) }])
    expect(usage.input).toEqual({ total: 10, incomplete: false })
    expect(usage.output).toEqual({ total: 3, incomplete: false })
    expect(work([{ usage: used(0, 0) }]).input).toEqual({ total: 0, incomplete: false })
  })

  it('marks a total that leaves out an unknown call and never makes unknown 0', () => {
    const partial = work([{ usage: used(10, 3) }, {}])
    expect(partial.input).toEqual({ total: 10, incomplete: true })
    expect(partial.calls[1]!.usage).toEqual({})
    const unknown = work([{}])
    expect(unknown.input).toEqual({ total: undefined, incomplete: true })
    expect(unknown.cost).toEqual({ notAdded: false, incomplete: true })
  })

  it('adds costs as decimals', () => {
    expect(addDecimals(['0.1', '0.2'])).toBe('0.3')
    expect(addDecimals(['999999999', '0.0125', '0.00000000000000000001'])).toBe('999999999.01250000000000000001')
    expect(work([{ usage: used(1, 1, '0.1', 'USD') }, { usage: used(1, 1, '0.2', 'usd') }]).cost).toEqual({ total: '0.3', currency: 'USD', notAdded: false, incomplete: false })
  })

  it.each<[string, Call[]]>([
    ['two currencies', [{ usage: used(1, 1, '1', 'USD') }, { usage: used(1, 1, '2', 'EUR') }]],
    ['a missing currency', [{ usage: used(1, 1, '1', 'USD') }, { usage: used(1, 1, '2') }]],
    ['two tier adapters', [{ usage: used(1, 1, '1', 'USD'), adapter: 'claude' }, { usage: used(1, 1, '2', 'USD'), adapter: 'codex' }]],
    ['two node runs', [{ usage: used(1, 1, '1', 'USD') }, { usage: used(1, 1, '2', 'USD'), nodeRun: 'r2' }]],
  ])('adds no cost over %s', (_, calls) => {
    expect(work(calls).cost).toEqual({ notAdded: true, incomplete: false })
  })

  it('shows the one known cost and marks it incomplete', () => {
    expect(work([{ usage: used(1, 1, '2') }, {}]).cost).toEqual({ total: '2', currency: undefined, notAdded: false, incomplete: true })
  })

  it('reads a member outside the event bounds as unknown', () => {
    expect(readUsage({ input_tokens: -1, output_tokens: 1.5, provider_cost: '1e3', currency: 'USD' })).toEqual({})
    expect(readUsage({ input_tokens: '5', provider_cost: 3 })).toEqual({})
    expect(readUsage({ provider_cost: '1', currency: 'not a code' })).toEqual({ cost: '1' })
    expect(readUsage({ provider_cost: '1000000001', currency: 'USD' })).toEqual({})
  })

  it('counts each node run of a node without a loop, the earlier one marked', () => {
    const view = run([{ usage: used(1, 2), nodeRun: 'r1' }, { usage: used(3, 4), nodeRun: 'r2' }], 'once')
    const usage = nodeUsage(view.nodes.once!, graph)!
    expect(usage.calls.map((c) => c.earlier)).toEqual([true, false])
    expect(usage.input).toEqual({ total: 4, incomplete: false })
  })

  it('marks the attempts of an earlier node run of a loop', () => {
    const calls = work([{ usage: used(1, 1), nodeRun: 'r1' }, { usage: used(1, 1), nodeRun: 'r2' }]).calls
    expect(calls.map((c) => c.earlier)).toEqual([true, false])
  })

  it('marks the node totals incomplete when the graph snapshot could not be read', () => {
    const usage = nodeUsage(run([{ usage: used(4, 2, '1', 'USD') }]).nodes.work!, { nodes: [], edges: [] })!
    expect([usage.input, usage.output]).toEqual([{ total: 4, incomplete: true }, { total: 2, incomplete: true }])
    expect(usage.cost).toEqual({ total: '1', currency: 'USD', notAdded: false, incomplete: true })
  })

  it('totals the run over Agent nodes only and has no run cost', () => {
    expect(runUsage(run([{ usage: used(10, 3, '1', 'USD') }, {}]), graph)).toEqual({ kind: 'tokens', input: { total: 10, incomplete: true }, output: { total: 3, incomplete: true } })
    const shellOnly: GraphSummary = { nodes: [{ id: 'work', type: 'shell', max_attempts: 3 }], edges: [] }
    expect(runUsage(run([{}]), shellOnly)).toEqual({ kind: 'notApplicable' })
    expect(nodeUsage(run([{}]).nodes.work!, shellOnly)).toBeUndefined()
  })

  it('is unknown without the graph and for a run with no Agent call yet', () => {
    expect(runUsage(run([{ usage: used(1, 1) }]), null)).toEqual({ kind: 'unknown' })
    expect(runUsage(reduceAll([] as ApEvent[]) as RunView, graph)).toEqual({ kind: 'unknown' })
  })

  it('marks every total incomplete when the graph snapshot could not be read', () => {
    const empty: GraphSummary = { nodes: [], edges: [] }
    expect(runUsage(run([{ usage: used(4, 2) }]), empty)).toEqual({ kind: 'tokens', input: { total: 4, incomplete: true }, output: { total: 2, incomplete: true } })
  })

  it('shows an older run as unknown', () => {
    const usage = work([{}, {}])
    expect([usage.input.total, usage.output.total, usage.cost.total]).toEqual([undefined, undefined, undefined])
  })
})
