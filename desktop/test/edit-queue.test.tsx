// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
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
    await (await request(0)).accept('# one\n')
    // The text of the second request proves that it was made after the first answer.
    expect(await request(1)).toMatchObject({ text: `${open.text}# one\n`, ops: [kind('command')] })
    expect(second()).toBeUndefined()
    await (await request(1)).accept('# two\n')
    await vi.waitFor(() => expect([first()?.ok, second()?.ok]).toEqual([true, true]))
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

  it.each<[string, Op, Op]>([
    ['a list after a change of the same list', list('a'), list('b')],
    ['a removal', bindings, { op: 'remove_port', node: 'n', direction: 'output', port: 'p' }],
    ['a value of a step that is being renamed', { op: 'rename_node', id: 'n', new_id: 'm' }, kind('command')],
    ["a field of the kind that is being replaced", kind('command'), { op: 'set_loop_config', node: 'n', path: ['field'], value: 'x' }],
  ])('does not wait when it was made from what the screen showed: %s', async (_name, first, next) => {
    await edit(first)
    const second = await edit(next)
    expect(await request(1), 'sent at once, for the text the person saw').toMatchObject({ text: open.text })
    await (await request(0)).accept('# one\n')
    expect(second(), 'told only after the first is in the draft').toBeUndefined()
    await (await request(1)).accept('# two\n')
    await vi.waitFor(() => expect(second()).toMatchObject({ ok: false, kept: true }))
    expect(g.doc?.draft).toBe(`${open.text}# one\n`)
  })

  it.each<[string, () => void]>([
    ['undo', () => g.undo()],
    ['typing', () => g.type(`${open.text}# typed\n`)],
  ])('gives way to %s while it waits', async (_name, rewrite) => {
    await edit(bindings)
    await (await request(0)).accept('# one\n')
    await edit(bindings)
    const waiting = await edit(kind('command'))
    await act(async () => rewrite())
    const text = g.doc?.draft
    await (await request(1)).accept('# two\n')
    await vi.waitFor(() => expect(waiting()).toMatchObject({ ok: false, kept: true }))
    expect(asked).toHaveLength(2)
    expect(g.doc?.draft).toBe(text)
  })

  it('gives up when a removal made while it waited may have taken away what it is about', async () => {
    await edit(bindings)
    const older = await edit(kind('command'))
    const removal = await edit({ op: 'remove_port', node: 'n', direction: 'output', port: 'p' })
    const newer = await edit(kind('text_equal'))
    await (await request(0)).accept('# one\n')
    await (await request(1)).accept('# removed\n')
    await (await request(2)).accept('# newer\n')
    await vi.waitFor(() => expect([older(), removal(), newer()]).toMatchObject(Array(3).fill({ ok: false, kept: true })))
    expect(asked, 'the older value never overtakes the newer one').toHaveLength(3)
    expect(g.doc?.draft).toBe(`${open.text}# one\n`)
  })

  it('does not reach another graph opened meanwhile, whose own edits do not wait for it', async () => {
    await edit(bindings)
    const second = await edit(kind('command'))
    await act(async () => g.open())
    await act(async () => g.discardAndLeave())
    const other = await edit(kind('text_equal'))
    await (await request(1)).accept('# other\n')
    await vi.waitFor(() => expect(other()?.ok).toBe(true))
    await (await request(0)).accept('# one\n')
    await vi.waitFor(() => expect(second()).toMatchObject({ ok: false, kept: true }))
    expect(g.doc?.draft).toBe(`${open.text}# other\n`)
  })
})
