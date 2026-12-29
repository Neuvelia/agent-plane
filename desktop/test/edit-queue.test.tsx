// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { useEdits, type Edits } from '../src/editor/inspector/useEdits'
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
let edits: Edits
let saveBeforeLeave: () => Promise<boolean>
let asked: Asked[]
/** The file as the engine reads it. */
let file: { text: string; hash: string }
let grants = 0

function Probe() {
  g = useGraphDocument()
  edits = useEdits(g, undefined, 'n')
  return null
}

beforeEach(async () => {
  asked = []
  file = open
  Object.assign(window, {
    agentplane: {
      request: vi.fn((method: string, path: string, body: { text: string; ops: Op[] }) => {
        if (path === '/graphs/stat') return Promise.resolve<Answer>({ status: 200, body: { exists: true, hash: file.hash } })
        if (path !== '/graphs/edit') return Promise.resolve<Answer>({ status: 200, body: method === 'PUT' ? { hash: 'h2' } : { ...open, ...file } })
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
      onSaveBeforeLeave: (handler: () => Promise<boolean>) => ((saveBeforeLeave = handler), () => undefined),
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
const value = (text: string): Op => ({ op: 'set_config', node: 'n', path: ['field'], value: text })
const bindings: Op = { op: 'set_loop_bindings', node: 'n', bindings: [] }
const removal: Op = { op: 'remove_port', node: 'n', direction: 'output', port: 'p' }

/**
 * The request that carries `op`, once it is made. Not "the first" or "the second" one: the text is
 * hashed on another thread before each request, so two edits sent at once can arrive in either order.
 */
async function request(op: Op): Promise<Asked> {
  const made = () => asked.find((a) => a.ops[0] === op)
  await act(() => vi.waitFor(() => expect(made()).toBeDefined()))
  return made()!
}
/** Sends an edit; `answer()` is what the control that made it was told, if anything yet. */
async function edit(op: Op, opts = {}) {
  let result: ApplyResult | undefined
  await act(async () => void g.applyOps([op], opts).then((r) => (result = r)))
  return () => result
}

describe('an edit made while another is unanswered', () => {
  it('waits and is applied to the result of the first one [F2.2-AC2]', async () => {
    const next = kind('command')
    const first = await edit(bindings)
    const second = await edit(next)
    await (await request(bindings)).accept('# one\n')
    // The text of the second request proves that it was made after the first answer.
    expect(await request(next)).toMatchObject({ text: `${open.text}# one\n` })
    expect(second()).toBeUndefined()
    await (await request(next)).accept('# two\n')
    await vi.waitFor(() => expect([first()?.ok, second()?.ok]).toEqual([true, true]))
    expect(g.doc?.draft).toBe(`${open.text}# one\n# two\n`)
    await act(async () => g.undo())
    expect(g.doc?.draft, 'each edit is its own undo step').toBe(`${open.text}# one\n`)
  })

  it('is still applied when the first one is refused, and the refusal stays on screen', async () => {
    const next = kind('command')
    await edit(bindings)
    const second = await edit(next)
    await (await request(bindings)).refuse('no such port')
    await (await request(next)).accept('# two\n')
    await vi.waitFor(() => expect(second()?.ok).toBe(true))
    expect(g.doc?.draft).toBe(`${open.text}# two\n`)
    expect(g.error?.message).toBe('no such port')
  })

  it.each<[string, Op, Op]>([
    ['a list after a change of the same list', list('a'), list('b')],
    ['a removal', bindings, removal],
    ['a value of a step that is being renamed', { op: 'rename_node', id: 'n', new_id: 'm' }, kind('command')],
    ["a field of the kind that is being replaced", kind('command'), { op: 'set_loop_config', node: 'n', path: ['field'], value: 'x' }],
  ])('does not wait when it was made from what the screen showed: %s', async (_name, first, next) => {
    await edit(first)
    const second = await edit(next)
    expect(await request(next), 'sent at once, for the text the person saw').toMatchObject({ text: open.text })
    await (await request(first)).accept('# one\n')
    expect(second(), 'told only after the first is in the draft').toBeUndefined()
    await (await request(next)).accept('# two\n')
    await vi.waitFor(() => expect(second()).toMatchObject({ ok: false, kept: true }))
    expect(g.doc?.draft).toBe(`${open.text}# one\n`)
  })

  const outside = { text: `${open.text}# outside\n`, hash: 'outside' }
  it.each<[string, string, () => unknown, boolean]>([
    ['undo', open.text, () => g.undo(), false],
    ['typing', `${open.text}# typed\n`, () => g.type(`${open.text}# typed\n`), false],
    ['a reload', outside.text, () => ((file = outside), g.reload()), false],
    // Clean when the focus comes, so the file is followed silently. Saved first: Save waits for edits that are unanswered (#547).
    ['a reload on focus', outside.text, () => ((file = outside), window.dispatchEvent(new Event('focus'))), true],
  ])('gives way to %s while it waits', async (_name, text, rewrite, savedFirst) => {
    const earlier = { ...bindings }
    await edit(earlier)
    await (await request(earlier)).accept('# one\n')
    if (savedFirst) await act(() => g.save())
    await edit(bindings)
    const waiting = await edit(kind('command'))
    await act(async () => void (await rewrite()))
    expect(g.doc?.draft).toBe(text)
    await (await request(bindings)).accept('# two\n')
    await vi.waitFor(() => expect(waiting()).toMatchObject({ ok: false, kept: true }))
    expect(asked).toHaveLength(2)
    expect(g.doc?.draft).toBe(text)
  })

  it('gives up when a removal made while it waited may have taken away what it is about', async () => {
    const newest = kind('text_equal')
    await edit(bindings)
    const older = await edit(kind('command'))
    const removed = await edit(removal)
    const newer = await edit(newest)
    await (await request(bindings)).accept('# one\n')
    await (await request(removal)).accept('# removed\n')
    await (await request(newest)).accept('# newer\n')
    await vi.waitFor(() => expect([older(), removed(), newer()]).toMatchObject(Array(3).fill({ ok: false, kept: true })))
    expect(asked, 'the older value never overtakes the newer one').toHaveLength(3)
    expect(g.doc?.draft).toBe(`${open.text}# one\n`)
  })

  it('does not reach another graph opened meanwhile, whose own edits do not wait for it', async () => {
    const theirs = value('b')
    await edit(bindings)
    const second = await edit(value('a'))
    await act(async () => g.open())
    await act(async () => g.discardAndLeave())
    const other = await edit(theirs)
    await (await request(theirs)).accept('# other\n')
    await vi.waitFor(() => expect(other()?.ok).toBe(true))
    await (await request(bindings)).accept('# one\n')
    await vi.waitFor(() => expect(second()).toMatchObject({ ok: false, kept: true }))
    expect(g.doc?.draft).toBe(`${open.text}# other\n`)
  })

  it('counts as refused when it is dropped: Save on the way out answers no', async () => {
    await edit(bindings)
    await edit(value('a'))
    let left: boolean | undefined
    await act(async () => void saveBeforeLeave().then((done) => (left = done)))
    await act(async () => g.type(`${open.text}# typed\n`))
    await (await request(bindings)).accept('# one\n')
    await vi.waitFor(async () => {
      await act(async () => undefined)
      expect(left).toBe(false)
    })
    expect(g.doc?.savedText, 'nothing was saved without it').toBe(open.text)
  })

  it('keeps the inspector busy until the last one is answered', async () => {
    const next = value('a')
    await act(async () => void edits.apply([bindings], 'loop'))
    await act(async () => void edits.apply([next], 'field'))
    await (await request(bindings)).accept('# one\n')
    expect(edits.busy).toBe(true)
    await (await request(next)).accept('# two\n')
    expect(edits.busy).toBe(false)
  })
})

describe('an edit that may take away what another one is about', () => {
  it.each<Op>([
    { op: 'rename_node', id: 'n', new_id: 'm' },
    { op: 'remove_node', id: 'n' },
    { op: 'update_port', node: 'n', direction: 'output', port: 'p', new_port: 'q' },
    removal,
    { op: 'set_loop', node: 'n', gate: { config: {} }, bindings: [] },
    { op: 'clear_loop', node: 'n' },
    { op: 'remove_loop_gate_input', node: 'n', port: 'p' },
    { op: 'set_config', node: 'n', path: ['kind'], value: 'command' },
    kind('command'),
  ])('$op: an older value gives up, and a newer one does not wait', async (move) => {
    const queue = createOpQueue()
    let answer!: () => void
    const first = queue.run([bindings], () => new Promise<void>((r) => (answer = r)))
    const older = queue.run([value('a')], async (giveUp) => giveUp)
    const moved = queue.run([move], () => first)
    const newer = vi.fn(async (giveUp: boolean) => giveUp)
    void queue.run([value('b')], newer)
    expect(newer, 'sent at once').toHaveBeenCalledWith(false)
    answer()
    await moved
    expect(await older).toBe(true)
  })
})
