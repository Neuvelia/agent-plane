// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { outdated } from '../src/editor/editQueue'
import type { Op } from '../src/editor/types'
import { useGraphDocument, type ApplyResult, type GraphDocument } from '../src/editor/useGraphDocument'

// #535: a change committed while the engine still answers the one before it.
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

type Answer = { status: number; body: unknown }
interface Sent {
  text: string
  ops: Op[]
  answer: (a: Answer) => void
}

const DROPPED = { ok: false, message: 'the text changed while the operation ran', kept: true }
const bind: Op = { op: 'set_loop_bindings', node: 'a', bindings: [{ from: 'candidate.outputs.stdout', to: 'gate.inputs.s1' }] }
const kind: Op = { op: 'set_loop_config', node: 'a', path: ['kind'], value: 'command' }
const refusal: Answer = { status: 422, body: { error: { code: 'E', message: 'no' }, detail: { code: 'E', message: 'no', op_index: 0 } } }

let root: Root
let g: GraphDocument
let sent: Sent[]

function Probe() {
  g = useGraphDocument()
  return null
}

beforeEach(async () => {
  sent = []
  const request = (_method: string, path: string, body?: unknown): Promise<Answer> => {
    if (path === '/graphs/open') return Promise.resolve({ status: 200, body: open })
    if (path !== '/graphs/edit') return Promise.resolve({ status: 500, body: {} })
    const { text, ops } = body as { text: string; ops: Op[] }
    return new Promise((answer) => sent.push({ text, ops, answer }))
  }
  Object.assign(window, {
    agentplane: {
      request,
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
      openGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }),
      setUnsaved: () => undefined,
    },
  })
  document.body.innerHTML = '<div id="root"></div>'
  root = createRoot(document.getElementById('root')!)
  await act(async () => root.render(createElement(Probe)))
  await act(async () => g.open())
})
afterEach(async () => {
  await act(async () => root.unmount())
})

const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)))
async function apply(...batches: Op[][]): Promise<Promise<ApplyResult>[]> {
  let results: Promise<ApplyResult>[] = []
  await act(async () => void (results = batches.map((ops) => g.applyOps(ops, { quiet: true }))))
  return results
}
async function answer(n: number, a: Answer) {
  await vi.waitFor(() => expect(sent.length, 'the edit was not sent').toBeGreaterThan(n))
  await act(async () => sent[n]!.answer(a))
  await turn()
}
const withText = (text: string): Answer => ({ status: 200, body: { ...open, text } })

describe('a change made while another is on its way', () => {
  it('[F2.2-AC2] is sent on the text the first one left, so both are in the graph', async () => {
    const [first, second] = await apply([bind], [kind])
    await answer(0, withText('bound'))
    await answer(1, withText('bound, kind'))
    expect(await first).toMatchObject({ ok: true })
    expect(await second).toMatchObject({ ok: true })
    expect(sent.map((s) => s.text)).toEqual([open.text, 'bound'])
    expect(g.doc?.draft).toBe('bound, kind')
    act(() => g.undo())
    expect(g.doc?.draft).toBe('bound')
  })

  it('waits for every one before it, in the order they were made', async () => {
    const name = (n: string): Op => ({ op: 'set_name', name: n })
    await apply([name('1')], [name('2')], [name('3')])
    await answer(0, withText('one'))
    expect(sent).toHaveLength(2)
    await answer(1, withText('two'))
    await answer(2, withText('three'))
    expect(sent.map((s) => s.text)).toEqual([open.text, 'one', 'two'])
    expect(g.doc?.draft).toBe('three')
  })

  it('is still sent when the first one is refused', async () => {
    const [first, second] = await apply([bind], [kind])
    await answer(0, refusal)
    await answer(1, withText('kind'))
    expect(await first).toMatchObject({ ok: false, message: 'no' })
    expect(await second).toMatchObject({ ok: true })
    expect(sent[1]!.text).toBe(open.text)
  })

  it('is not sent when the person typed meanwhile: their text wins', async () => {
    const [first, second] = await apply([bind], [kind])
    await act(async () => g.type('typed'))
    await answer(0, withText('bound'))
    expect(await first).toEqual(DROPPED)
    expect(await second).toEqual(DROPPED)
    expect(sent).toHaveLength(1)
    expect(g.doc?.draft).toBe('typed')
  })

  it('is not sent when it would undo the first one, and says so', async () => {
    const [, second] = await apply([bind], [{ op: 'set_loop_bindings', node: 'a', bindings: [] }])
    await answer(0, withText('bound'))
    expect(await second).toEqual(DROPPED)
    expect(sent).toHaveLength(1)
    expect(g.doc?.draft).toBe('bound')
  })
})

describe('outdated', () => {
  const config = (path: string[], value: string | string[], node = 'a'): Op => ({ op: 'set_config', node, path, value })
  const cases: [string, Op, Op, boolean][] = [
    ['a kind after new bindings', kind, bind, false],
    ['a list of bindings after another', bind, bind, true],
    ['a field of the old kind after a new kind', { op: 'set_loop_config', node: 'a', path: ['pointer'], value: '/x' }, kind, true],
    ['a second choice of kind', kind, kind, false],
    ['a field of the step after a kind of its loop', config(['command'], 'x'), kind, false],
    ['a list after a change to the same list', config(['args'], ['a']), config(['args'], ['b']), true],
    ['a list after a change to another field', config(['args'], ['a']), config(['cwd'], 'b'), false],
    ['a list after a change to another step', config(['args'], ['a']), config(['args'], ['b'], 'b'), false],
    ['a newer single value', config(['cwd'], 'a'), config(['cwd'], 'b'), false],
    ['units after a rename', { op: 'set_units', units: ['a'] }, { op: 'rename_node', id: 'a', new_id: 'b' }, true],
  ]
  it.each(cases)('%s', (_name, op, earlier, want) => {
    expect(outdated([op], [{ ops: [earlier], text: '' }])).toBe(want)
  })
})
