// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import empty from './fixtures/graph-open-empty.json'
import { useEdits, type Edits } from '../src/editor/inspector/useEdits'
import type { Op } from '../src/editor/types'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'

// roadmap: F2.1 #547 - Save and Save and run wait for a change still on its way to the engine.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

/** A graph with one step: an empty one is never run. */
const open = { ...empty, definition: { ...empty.definition, nodes: { a: { type: 'shell', config: {} } } } }

type Answer = { status: number; body: unknown }
interface Write {
  base_hash: string | null
  text: string
}

let root: Root
let g: GraphDocument
let edits: Edits
let saveBeforeLeave: () => Promise<boolean>
/** The file of every grant: a write from another hash than this one is a conflict, as in the engine. */
let disk: { hash: string; text: string }
let writes: Write[]
let runs: { graph_grant: string; inputs: string[] }[]
/** Edits the engine has not answered. */
let asked: { text: string; answer: (a: Answer) => void }[]
/** Set to hold writes: each waits here until it is called. */
let heldWrites: (() => void)[] | null
let grants: number

async function write(body: Write): Promise<Answer> {
  writes.push(body)
  if (heldWrites) await new Promise<void>((go) => heldWrites!.push(go))
  if (body.base_hash !== disk.hash) return { status: 409, body: { error: { code: 'conflict', message: 'changed' }, current_hash: disk.hash } }
  disk = { hash: `h${writes.length}`, text: body.text }
  return { status: 200, body: { hash: disk.hash } }
}

function request(method: string, path: string, body: never): Promise<Answer> {
  if (path === '/graphs/edit') return new Promise((answer) => asked.push({ text: (body as { text: string }).text, answer }))
  if (method === 'PUT') return write(body)
  if (path === '/graphs/validate') return Promise.resolve({ status: 200, body: { status: 'valid', diagnostics: [], version: `v of ${(body as { text: string }).text}` } })
  if (path === '/runs') return Promise.resolve({ status: 202, body: { run_id: `r${runs.push(body)}` } })
  return Promise.resolve(path === '/graphs/open' ? { status: 200, body: open } : { status: 500, body: {} })
}

function Probe() {
  g = useGraphDocument()
  edits = useEdits(g, open.definition as never, 'a')
  return null
}

beforeEach(async () => {
  disk = { hash: open.hash, text: open.text }
  writes = []
  runs = []
  asked = []
  heldWrites = null
  grants = 0
  Object.assign(window, {
    tarmind: {
      request,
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

const rename: Op[] = [{ op: 'rename_node', id: 'a', new_id: 'b' }]
/** Sends an edit and leaves it unanswered. Quiet: its refusal is told beside a field. */
const sendEdit = (quiet = true) => act(async () => void g.applyOps(rename, { quiet }))
/** Starts something and leaves it running; the answer is wrapped, so that awaiting this does not await it. */
async function start<T>(action: () => Promise<T>): Promise<{ done: Promise<T> }> {
  let done!: Promise<T>
  await act(async () => void (done = action()))
  return { done }
}
/** Edits are sent after their text is hashed on another thread. */
async function answer(n: number, a: Answer) {
  await vi.waitFor(() => expect(asked.length, 'the edit was not sent').toBeGreaterThan(n))
  await act(async () => asked[n]!.answer(a))
}
const accept = async (n = 0) => {
  await vi.waitFor(() => expect(asked.length, 'the edit was not sent').toBeGreaterThan(n))
  await answer(n, { status: 200, body: { ...open, text: `${asked[n]!.text}# edited\n`, results: [] } })
}
const refuse = (message: string) => answer(0, { status: 422, body: { error: { code: 'E', message }, detail: { code: 'E', message, op_index: 0 } } })
const finish = <T,>(...all: { done: Promise<T> }[]) => act(() => Promise.all(all.map((a) => a.done)))
const releaseWrite = (n: number) => act(async () => heldWrites![n]!())
const editedText = `${open.text}# edited\n`

/** Save and run with its panel answered at once. */
async function saveAndRun(inputs: string[]): Promise<string | null> {
  const ready = await g.prepareRun()
  return ready && g.startRun(ready, inputs)
}

describe('with a change on its way', () => {
  it('Save writes the change once the engine has answered', async () => {
    await sendEdit()
    const save = await start(() => g.save())
    expect(writes).toHaveLength(0)
    await accept()
    await finish(save)
    expect(writes).toEqual([expect.objectContaining({ base_hash: open.hash, text: editedText })])
  })

  it('Save and run runs the file with the change, though the graph was clean before', async () => {
    await sendEdit()
    const run = await start(() => saveAndRun([]))
    expect(runs).toHaveLength(0)
    await accept()
    expect(await finish(run)).toEqual(['r1'])
    expect(disk.text).toBe(editedText)
    expect(g.error).toBeNull()
  })

  it.each(['Save first', 'Save and run first'])('Save and Save and run together write once and start once: %s', async (order) => {
    await sendEdit()
    let run!: Promise<string | null>
    const both = await start(() => {
      const save = order === 'Save first' ? g.save() : undefined
      run = saveAndRun([])
      return Promise.all([save ?? g.save(), run])
    })
    await accept()
    await finish(both)
    expect(await run).toBe('r1')
    expect(writes).toHaveLength(1)
    expect(runs).toHaveLength(1)
    expect(g.doc?.conflict).toBeUndefined()
  })

  it('a second Save and run starts nothing more, and the run has the inputs of the first', async () => {
    await sendEdit()
    const first = await start(() => saveAndRun(['a=1']))
    const second = await start(() => saveAndRun(['a=2']))
    await accept()
    expect(await finish(first, second)).toEqual(['r1', 'r1'])
    expect(writes).toHaveLength(1)
    expect(runs).toEqual([expect.objectContaining({ inputs: ['a=1'] })])
  })

  it('Save and run asks for the version of the file, not of a change answered during the write', async () => {
    heldWrites = []
    await sendEdit()
    const run = await start(() => saveAndRun([]))
    await accept()
    await vi.waitFor(() => expect(heldWrites).toHaveLength(1))
    await sendEdit()
    await answer(1, { status: 200, body: { ...open, text: `${editedText}# later\n`, version: 'later', results: [] } })
    await releaseWrite(0)
    expect(await finish(run)).toEqual(['r1'])
    expect(disk.text).toBe(editedText)
    expect(runs).toEqual([expect.objectContaining({ graph_version: `v of ${editedText}` })])
  })

  it('a preview that leads to an edit is waited for together with that edit', async () => {
    await act(async () => void edits.intend(rename, 'port'))
    const run = await start(() => saveAndRun([]))
    await answer(0, { status: 200, body: open })
    expect(writes).toHaveLength(0)
    await accept(1)
    expect(await finish(run)).toEqual(['r1'])
    expect(disk.text).toBe(editedText)
  })

  it('Save on the way out writes together with a Save that waits', async () => {
    await sendEdit()
    const save = await start(() => g.save())
    let left: boolean | undefined
    await act(async () => void saveBeforeLeave().then((done) => (left = done)))
    await accept()
    await finish(save)
    // Leaving waits for renders, which `act` makes when it ends.
    await vi.waitFor(async () => {
      await act(async () => undefined)
      expect(left).toBe(true)
    })
    expect(writes).toHaveLength(1)
  })

  it('shows that it is saving until it is done', async () => {
    await sendEdit()
    const save = await start(() => g.save())
    expect(g.busy).toBe('saving')
    await accept()
    await finish(save)
    expect(g.busy).toBeNull()
  })
})

describe('when the change is refused', () => {
  it('Save and run starts nothing and points to the field that says why', async () => {
    await sendEdit()
    const run = await start(() => saveAndRun([]))
    await refuse('name taken')
    expect(await finish(run)).toEqual([null])
    expect([writes, runs]).toEqual([[], []])
    expect(g.error?.message).toContain('not in the graph yet')
    expect(g.busy).toBeNull()
  })

  it.each(['save', 'saveAndRun'] as const)('%s keeps the reason of an edit that has no field to say it', async (action) => {
    await sendEdit(false)
    const pressed = await start<unknown>(() => (action === 'save' ? g.save() : saveAndRun([])))
    await refuse('name taken')
    await finish(pressed)
    expect([writes, runs]).toEqual([[], []])
    expect(g.error).toEqual({ kind: 'save', message: 'name taken' })
  })
})

describe('when another graph is open by the time the change is answered', () => {
  const openAnother = async () => {
    await act(async () => g.open())
    await act(async () => g.discardAndLeave())
    expect(g.doc?.grant).toBe('g2')
  }

  it.each([
    ['save', 'accepted'],
    ['save', 'refused'],
    ['saveAndRun', 'accepted'],
    ['saveAndRun', 'refused'],
  ] as const)('%s stops without a word: change %s', async (action, verdict) => {
    await sendEdit(false)
    const pressed = await start<unknown>(() => (action === 'save' ? g.save() : saveAndRun([])))
    await openAnother()
    await (verdict === 'accepted' ? accept() : refuse('name taken'))
    await finish(pressed)
    expect([writes, runs]).toEqual([[], []])
    expect(g.error).toBeNull()
    expect(g.doc).toMatchObject({ grant: 'g2', draft: open.text })
  })

  it.each(['save', 'saveAndRun'] as const)('%s stops after a preview, which leaving does not ask about', async (action) => {
    await act(async () => void g.previewOps(rename))
    const pressed = await start<unknown>(() => (action === 'save' ? g.save() : saveAndRun([])))
    await act(async () => g.open())
    await accept()
    await finish(pressed)
    expect(g.doc?.grant).toBe('g2')
    expect([writes, runs]).toEqual([[], []])
  })

  it('the other graph is saved and run without waiting for the first', async () => {
    await sendEdit()
    await start(() => saveAndRun([]))
    await openAnother()
    expect(g.busy).toBeNull()
    await act(async () => g.type(`${open.text}# theirs\n`))
    expect(await finish(await start(() => saveAndRun([])))).toEqual(['r1'])
    expect(runs).toEqual([expect.objectContaining({ graph_grant: 'g2' })])
  })

  it('a conflict of a write under way is not shown on the other graph', async () => {
    await act(async () => g.type(`${open.text}# typed\n`))
    heldWrites = []
    const save = await start(() => g.save())
    await openAnother()
    disk.hash = 'outside'
    await releaseWrite(0)
    await finish(save)
    expect(g.doc?.conflict).toBeUndefined()
  })
})

describe('while a write is in progress', () => {
  const typed = (line: string) => act(async () => g.type(`${open.text}# ${line}\n`))

  it('Save writes newer text after it, from the hash it left', async () => {
    await typed('one')
    heldWrites = []
    const first = await start(() => g.save())
    await typed('two')
    const second = await start(() => g.save())
    expect(writes, 'never two at once').toHaveLength(1)
    await releaseWrite(0)
    await vi.waitFor(() => expect(writes).toHaveLength(2))
    await releaseWrite(1)
    await finish(first, second)
    expect(disk.text).toBe(`${open.text}# two\n`)
    expect(g.doc?.conflict).toBeUndefined()
    expect(g.doc?.savedText).toBe(g.doc?.draft)
  })

  it('Save of the same text joins the write of Save and run', async () => {
    await typed('one')
    heldWrites = []
    const run = await start<unknown>(() => saveAndRun([]))
    const save = await start<unknown>(() => g.save())
    await releaseWrite(0)
    expect(await finish(run, save)).toEqual(['r1', undefined])
    expect(writes).toHaveLength(1)
    expect(runs).toHaveLength(1)
  })

  it('nothing is written again after a real conflict', async () => {
    await typed('one')
    heldWrites = []
    disk.hash = 'outside'
    const save = await start<unknown>(() => g.save())
    const run = await start<unknown>(() => saveAndRun([]))
    await releaseWrite(0)
    expect(await finish(save, run)).toEqual([undefined, null])
    expect(writes).toHaveLength(1)
    expect(runs).toHaveLength(0)
    expect(g.doc?.conflict).toEqual({ kind: 'changed', currentHash: 'outside' })
  })
})
