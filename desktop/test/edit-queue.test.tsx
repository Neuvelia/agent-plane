// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { createOpQueue } from '../src/editor/opQueue'
import type { Op } from '../src/editor/types'
import { useGraphDocument, type ApplyResult, type GraphDocument } from '../src/editor/useGraphDocument'

// #535: an edit made before the engine answered the previous one was dropped.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

type Answer = { status: number; body: unknown }
interface Asked {
  text: string
  ops: Op[]
  /** Answers with the text the engine would write: the sent one plus a line. */
  accept: (line: string) => Promise<void>
  refuse: (message: string) => Promise<void>
}

let root: Root
let g: GraphDocument
let asked: Asked[]
let grants = 0

function Probe() {
  g = useGraphDocument()
  return null
}

beforeEach(async () => {
  asked = []
  Object.assign(window, {
    agentplane: {
      request: vi.fn((method: string, path: string, body: { text: string; ops: Op[] }) => {
        if (path !== '/graphs/edit') return Promise.resolve<Answer>({ status: 200, body: method === 'PUT' ? { hash: 'h2' } : open })
        return new Promise<Answer>((answer) => {
          const settle = (a: Answer) => act(async () => answer(a))
          asked.push({
            text: body.text,
            ops: body.ops,
            accept: (line) => settle({ status: 200, body: { ...open, text: body.text + line, results: [] } }),
            refuse: (message) => settle({ status: 422, body: { error: { code: 'E', message }, detail: { code: 'E', message } } }),
          })
        })
      }),
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
      openGraph: async () => ({ ok: true, grant: `g${++grants}`, label: 'a.yaml' }),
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

const kind = (value: string): Op => ({ op: 'set_loop_config', node: 'n', path: ['kind'], value })
const list = (...value: string[]): Op => ({ op: 'set_config', node: 'n', path: ['args'], value })
const bindings: Op = { op: 'set_loop_bindings', node: 'n', bindings: [] }

/** The request number `n` (from 0), once it is made: the text is hashed first. */
async function request(n: number): Promise<Asked> {
  await act(() => vi.waitFor(() => expect(asked.length).toBeGreaterThan(n)))
  return asked[n]!
}
/** Resolves after every request an edit could have led to by now. */
const settled = () => act(() => new Promise<void>((r) => setTimeout(r, 20)))

/** Sends an edit; `answer()` is what the control that made it was told, if anything yet. */
async function edit(op: Op, opts = {}) {
  let result: ApplyResult | undefined
  await act(async () => void g.applyOps([op], opts).then((r) => (result = r)))
  return () => result
}

describe('an edit made while another is unanswered', () => {
  it('waits and is applied to the result of the first one', async () => {
    const first = await edit(bindings)
    const second = await edit(kind('command'))
    await settled()
    expect(asked).toHaveLength(1)
    await (await request(0)).accept('# one\n')
    expect(await request(1)).toMatchObject({ text: `${open.text}# one\n`, ops: [kind('command')] })
    expect(second()).toBeUndefined()
    await (await request(1)).accept('# two\n')
    expect([first()?.ok, second()?.ok]).toEqual([true, true])
    expect(g.doc?.draft).toBe(`${open.text}# one\n# two\n`)
    await act(async () => g.undo())
    expect(g.doc?.draft, 'each edit is its own undo step').toBe(`${open.text}# one\n`)
  })

  it('is still applied when the first one is refused, and the refusal stays on screen', async () => {
    await edit(bindings)
    const second = await edit(kind('command'))
    await (await request(0)).refuse('no such port')
    await (await request(1)).accept('# two\n')
    await vi.waitFor(() => expect(second()?.ok).toBe(true))
    expect(g.doc?.draft).toBe(`${open.text}# two\n`)
    expect(g.error?.message).toBe('no such port')
  })

  it('never writes a list over a change to the same list that it does not know', async () => {
    await edit(list('a'))
    const second = await edit(list('b'))
    expect(second()).toMatchObject({ ok: false, kept: true })
    await (await request(0)).accept('# one\n')
    await settled()
    expect(asked).toHaveLength(1)
    expect(g.doc?.draft).toBe(`${open.text}# one\n`)
    const again = await edit(list('a', 'b'))
    await (await request(1)).accept('# two\n')
    await vi.waitFor(() => expect(again()?.ok).toBe(true))
  })

  it('is not applied when the person agreed to a preview of the older text', async () => {
    await edit(bindings)
    expect((await edit({ op: 'remove_port', node: 'n', direction: 'output', port: 'p' }, { previewed: true }))()).toMatchObject({ ok: false, kept: true })
    await (await request(0)).accept('# one\n')
    await settled()
    expect(asked).toHaveLength(1)
  })

  it('does not reach another graph opened meanwhile', async () => {
    await edit(bindings)
    const second = await edit(kind('command'))
    await act(async () => g.open())
    await act(async () => g.discardAndLeave())
    await (await request(0)).accept('# one\n')
    expect(second()).toMatchObject({ ok: false, kept: true })
    await settled()
    expect(asked).toHaveLength(1)
    expect(g.doc?.draft).toBe(open.text)
  })
})

describe('what counts as the same value', () => {
  const pending = (op: Op) => {
    const queue = createOpQueue()
    void queue.run([op], () => new Promise(() => undefined))
    return (next: Op) => queue.wouldUndo([next])
  }
  it.each<[string, Op, Op, boolean]>([
    ['a list after the same list was cleared', { op: 'unset_config', node: 'n', path: ['args'] }, list('b'), true],
    ['a list of another node', { op: 'set_config', node: 'm', path: ['args'], value: ['a'] }, list('b'), false],
    ['another key', kind('command'), list('b'), false],
    ['a single value, where the last one counts', kind('command'), kind('text_equal'), false],
    ['the same key of the node and of its loop', { op: 'set_loop_config', node: 'n', path: ['args'], value: ['a'] }, list('b'), false],
    ['the bindings of one loop', bindings, bindings, true],
  ])('%s', (_name, first, next, undone) => {
    expect(pending(first)(next)).toBe(undone)
  })
})
