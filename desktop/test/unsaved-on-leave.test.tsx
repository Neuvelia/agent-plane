// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { KEPT, TextCommit } from '../src/editor/inspector/TextCommit'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'

// The renderer half of "unsaved edits survive close and reload" (F2.1 requirement 18):
// when the page cancels its unload, and what "Save" in main's question does.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

type Answer = { status: number; body: unknown }
const saved: Answer = { status: 200, body: { hash: 'h2' } }

let root: Root
let g: GraphDocument
let saveBeforeLeave: () => Promise<boolean>
let leaveAsked: () => void
let bit = false
const request = vi.fn<(method: string, path: string, body?: unknown) => Promise<Answer>>()
const refused = vi.fn()
const commit = vi.fn<(text: string) => unknown>()

function Probe() {
  g = useGraphDocument({ onSaveRefused: refused })
  return createElement(TextCommit, { value: 'old', onCommit: commit, testId: 'field' })
}

beforeEach(async () => {
  request.mockReset()
  request.mockImplementation(async (method, path) => (path === '/graphs/open' ? { status: 200, body: open } : method === 'PUT' ? saved : { status: 500, body: {} }))
  refused.mockReset()
  commit.mockReset()
  bit = false
  Object.assign(window, {
    agentplane: {
      request,
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
      openGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }),
      newGraph: async () => ({ ok: true, grant: 'n', label: 'new.yaml' }),
      setUnsaved: (value: boolean) => void (bit = value),
      onSaveBeforeLeave: (handler: () => Promise<boolean>, asked: () => void) => {
        saveBeforeLeave = handler
        leaveAsked = asked
        return () => undefined
      },
    },
  })
  document.body.innerHTML = '<div id="root"></div>'
  root = createRoot(document.getElementById('root')!)
  await act(async () => root.render(createElement(Probe)))
})
afterEach(async () => {
  await act(async () => root.unmount())
})

/** Whether the page would cancel a close, quit or reload now. */
function holds(): boolean {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}
const openGraph = () => act(async () => g.open())
const edit = () => act(async () => g.type(open.text + '# typed\n'))
const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)))
/** React flushes effects when an act scope ends, so the answer is awaited over several of them. */
async function finishSave(answer: Promise<boolean>): Promise<boolean> {
  let ok: boolean | undefined
  void answer.then((v) => (ok = v))
  for (let i = 0; i < 50 && ok === undefined; i++) await turn()
  expect(ok, 'the save request was never answered').not.toBeUndefined()
  return ok!
}
async function startSave() {
  let answer!: Promise<boolean>
  await act(async () => void (answer = saveBeforeLeave()))
  await turn()
  return { answer }
}
const save = async () => finishSave((await startSave()).answer)
const saves = () => request.mock.calls.filter(([method]) => method === 'PUT')
const field = () => document.querySelector<HTMLInputElement>('[data-testid="field"]')!
const typeInField = (text: string) =>
  act(async () => {
    field().focus()
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(field(), text)
    field().dispatchEvent(new Event('input', { bubbles: true }))
  })

describe('cancelling the unload', () => {
  it('not with no graph, nor with a clean one', async () => {
    expect(holds()).toBe(false)
    await openGraph()
    expect(holds()).toBe(false)
  })

  it('with a changed draft, until it is saved', async () => {
    await openGraph()
    await edit()
    expect(holds()).toBe(true)
    await act(() => g.save())
    expect(holds()).toBe(false)
  })

  it('with a new graph that was never saved', async () => {
    await act(async () => g.create())
    expect(holds()).toBe(true)
  })

  it('with text in a field that has not committed yet', async () => {
    await openGraph()
    await typeInField('typed')
    expect(holds()).toBe(true)
  })
})

describe('the bit main is told', () => {
  it('follows the draft, at once when typing', async () => {
    await openGraph()
    expect(bit).toBe(false)
    let before = false
    await act(async () => {
      g.type(open.text + '# typed\n')
      before = bit // not rendered yet
    })
    expect(before).toBe(true)
    await act(() => g.save())
    expect(bit).toBe(false)
  })

  // The render is held back: inside `act` React renders only when the scope ends.
  // `look` is any of the other things that make the hook report (an input, a
  // changed mark) arriving in that moment.
  const look = () => void document.dispatchEvent(new Event('input'))
  async function beforeRender(change: () => void) {
    let seen: { bit: boolean; holds: boolean } | undefined
    await act(async () => {
      change()
      look()
      seen = { bit, holds: holds() }
    })
    return seen!
  }
  const unsaved = { bit: true, holds: true }
  const savedEdit = async () => {
    await openGraph()
    await edit()
    await act(() => g.save())
  }

  it('holds from a typed change on, before it is rendered', async () => {
    await openGraph()
    expect(await beforeRender(() => g.type(open.text + '# typed\n'))).toEqual(unsaved)
  })

  it('holds from an undo of a saved edit on, before it is rendered', async () => {
    await savedEdit()
    expect(await beforeRender(() => g.undo())).toEqual(unsaved)
  })

  it('holds from a redo on, before it is rendered', async () => {
    await savedEdit()
    await act(async () => g.undo())
    await act(() => g.save())
    expect(bit).toBe(false)
    expect(await beforeRender(() => g.redo())).toEqual(unsaved)
  })

  it('holds from the answer to an edit on, before it is rendered', async () => {
    await openGraph()
    let answer!: (a: Answer) => void
    request.mockImplementation((_method, path) => (path === '/graphs/edit' ? new Promise((r) => (answer = r)) : Promise.resolve({ status: 500, body: {} })))
    await act(async () => void g.applyOps([]))
    await vi.waitFor(() => expect(answer, 'the edit was not sent').toBeTypeOf('function'))
    let seen: { bit: boolean; holds: boolean } | undefined
    await act(async () => {
      answer({ status: 200, body: { ...open, text: open.text + '# edited\n' } })
      await new Promise((r) => setTimeout(r, 5))
      look()
      seen = { bit, holds: holds() }
    })
    expect(seen).toEqual(unsaved)
  })

  it('clears on an undo back to the saved text', async () => {
    await openGraph()
    await edit()
    expect(bit).toBe(true)
    await act(async () => g.undo())
    expect(bit).toBe(false)
    expect(holds()).toBe(false)
  })

  it('clears when another graph is opened, or the graph is closed, over a changed one', async () => {
    await openGraph()
    await edit()
    await openGraph() // asks in the app
    await act(() => g.discardAndLeave())
    expect(bit).toBe(false)
    await edit()
    await act(async () => g.close())
    await act(() => g.discardAndLeave())
    expect(bit).toBe(false)
    expect(holds()).toBe(false)
  })

  it('stays with the draft through an engine restart', async () => {
    await openGraph()
    const gone = { status: 404, body: { error: { code: 'not_found', message: 'unknown grant: open the graph again' } } }
    request.mockResolvedValue(gone)
    await act(async () => void (await g.applyOps([])))
    expect(bit).toBe(false) // nothing was changed
    await edit()
    await act(() => g.save())
    expect(bit).toBe(true)
    expect(holds()).toBe(true)
  })

  it('follows a field and a new entry, and ends with them', async () => {
    await openGraph()
    await typeInField('typed')
    await turn()
    expect(bit).toBe(true)
    await typeInField('old')
    await turn()
    expect(bit).toBe(false)
    const entry = document.createElement('input')
    entry.setAttribute('data-entry', '')
    await act(async () => void document.body.append(entry))
    await act(async () => {
      entry.value = 'name'
      entry.dispatchEvent(new Event('input', { bubbles: true }))
    })
    expect(bit).toBe(true)
    expect(holds()).toBe(true)
    await act(async () => entry.remove())
    await turn()
    expect(bit).toBe(false)
    expect(holds()).toBe(false)
  })

  it('is not set by a request that only reads', async () => {
    await openGraph()
    request.mockImplementation(() => new Promise(() => undefined))
    await act(async () => void g.previewOps([]))
    expect(bit).toBe(false)
    expect(holds()).toBe(false)
    await act(async () => void g.applyOps([]))
    expect(bit).toBe(true)
  })
})

describe('Save on the way out', () => {
  it('saves the draft through the hash check and leaves nothing to hold', async () => {
    await openGraph()
    await edit()
    expect(await save()).toBe(true)
    expect(saves()).toEqual([['PUT', '/graphs/save', { grant: 'g', base_hash: open.hash, text: open.text + '# typed\n' }]])
    expect(holds()).toBe(false)
    expect(refused).not.toHaveBeenCalled()
  })

  it('creates the file of a new graph', async () => {
    await act(async () => g.create())
    expect(await save()).toBe(true)
    expect(saves()[0]![2]).toMatchObject({ grant: 'n', base_hash: null })
  })

  it.each([
    ['changed on disk', { status: 409, body: { error: { code: 'conflict' }, current_hash: 'x' } }],
    ['gone', { status: 409, body: { error: { code: 'gone' } } }],
    ['engine down', { status: 500, body: { error: { code: 'internal', message: 'down' } } }],
  ])('a refused save (%s) answers no, keeps the draft and says so', async (_name, answer) => {
    await openGraph()
    await edit()
    request.mockResolvedValue(answer)
    expect(await save()).toBe(false)
    expect(g.doc!.draft).toContain('# typed')
    expect(g.doc!.conflict ?? g.error).toBeTruthy()
    expect(refused).toHaveBeenCalledTimes(1)
    expect(holds()).toBe(true)
  })

  it('text typed while the save ran is still held', async () => {
    await openGraph()
    await edit()
    let finish!: (a: Answer) => void
    request.mockImplementation((method) => (method === 'PUT' ? new Promise((r) => (finish = r)) : Promise.resolve({ status: 500, body: {} })))
    const { answer } = await startSave()
    await act(async () => g.type(open.text + '# typed more\n'))
    await act(async () => finish(saved))
    expect(await finishSave(answer)).toBe(true)
    expect(holds()).toBe(true)
  })

  it('waits for a save already running instead of sending a second one with a stale hash', async () => {
    await openGraph()
    await edit()
    let finish!: (a: Answer) => void
    request.mockImplementation((method) => (method === 'PUT' ? new Promise((r) => (finish = r)) : Promise.resolve({ status: 500, body: {} })))
    await act(async () => void g.save())
    const { answer } = await startSave()
    await act(async () => finish(saved))
    expect(await finishSave(answer)).toBe(true)
    expect(saves()).toHaveLength(1)
  })

  it('commits a focused field first, and saves what the engine made of it', async () => {
    await openGraph()
    commit.mockImplementation((text) => g.applyOps([{ op: 'rename_node', id: 'a', new_id: text }]))
    const edited = { ...open, text: open.text + '# renamed\n' }
    request.mockImplementation(async (method, path) => (path === '/graphs/edit' ? { status: 200, body: edited } : method === 'PUT' ? saved : { status: 500, body: {} }))
    await typeInField('typed')
    expect(await save()).toBe(true)
    expect(commit).toHaveBeenCalledWith('typed')
    expect(saves()[0]![2]).toMatchObject({ text: edited.text })
  })

  const rename = (text: string) => g.applyOps([{ op: 'rename_node', id: 'a', new_id: text }], { quiet: true }).then((r) => r.ok || (r.kept ? KEPT : false))
  const slowEdits = () => {
    const answers: ((a: Answer) => void)[] = []
    request.mockImplementation((method, path) => (path === '/graphs/edit' ? new Promise((r) => answers.push(r)) : Promise.resolve(method === 'PUT' ? saved : { status: 500, body: {} })))
    const answer = async (n: number, text: string) => {
      await vi.waitFor(() => expect(answers.length, 'the edit was not sent').toBeGreaterThan(n))
      await act(async () => answers[n]!({ status: 200, body: { ...open, text } }))
    }
    return { answers, answer }
  }

  it('lets an edit already on its way land before a field commits, so both are saved', async () => {
    await openGraph()
    commit.mockImplementation(rename)
    const engine = slowEdits()
    await act(async () => void g.applyOps([]))
    await typeInField('typed')
    const { answer } = await startSave()
    expect(commit).not.toHaveBeenCalled()
    await engine.answer(0, open.text + '# first\n')
    await turn()
    expect(commit).toHaveBeenCalledWith('typed')
    await engine.answer(1, open.text + '# first\n# second\n')
    expect(await finishSave(answer)).toBe(true)
    expect(saves()[0]![2]).toMatchObject({ text: open.text + '# first\n# second\n' })
  })

  it('keeps a field whose operation was dropped, and does not say yes', async () => {
    await openGraph()
    commit.mockImplementation(rename)
    const engine = slowEdits()
    await typeInField('typed')
    await act(async () => field().blur())
    await act(async () => g.type(open.text + '# typed meanwhile\n'))
    await engine.answer(0, open.text + '# renamed\n')
    await turn()
    expect(field().value).toBe('typed')
    expect(await save()).toBe(false)
    expect(saves()).toHaveLength(0)
  })

  it('counts a refusal that came while the person was being asked', async () => {
    await openGraph()
    await edit()
    commit.mockImplementation(rename)
    request.mockResolvedValue({ status: 422, body: { error: { code: 'E', message: 'no' }, detail: { code: 'E', message: 'no', op_index: 0 } } })
    await typeInField('typed')
    await act(async () => leaveAsked())
    request.mockClear()
    await act(async () => field().blur()) // the dialog takes the focus
    await vi.waitFor(() => expect(request).toHaveBeenCalled()) // sent after hashing the text
    await turn()
    request.mockResolvedValue(saved)
    expect(await save()).toBe(false)
    expect(saves()).toHaveLength(0)
    expect(g.error?.message).toContain('not in the graph yet')
  })

  it('does not hold a refusal after a cancelled close against a later save in the app', async () => {
    await openGraph()
    await edit()
    await act(async () => leaveAsked()) // main asked, and the person cancelled
    request.mockResolvedValue({ status: 422, body: { error: { code: 'E', message: 'no' }, detail: { code: 'E', message: 'no', op_index: 0 } } })
    await act(async () => void (await rename('b')))
    request.mockResolvedValue(saved)
    await act(async () => g.close())
    expect(g.leave).not.toBeNull()
    act(() => void g.saveAndLeave())
    for (let i = 0; i < 50 && g.leave !== null; i++) await turn()
    expect(saves()).toHaveLength(1)
    expect(g.leave).toBeNull()
  })

  it('shows why it did not save over an older error', async () => {
    await openGraph()
    request.mockResolvedValue({ status: 500, body: { error: { code: 'internal', message: 'an older failure' } } })
    await act(() => g.save())
    await edit()
    await act(() => g.save())
    expect(g.error?.message).toContain('an older failure')
    commit.mockImplementation(() => KEPT)
    await typeInField('abc')
    expect(await save()).toBe(false)
    expect(g.error?.message).toContain('not in the graph yet')
  })

  it('does not say yes over a value the field kept, and shows why', async () => {
    await openGraph()
    commit.mockImplementation(() => KEPT)
    await typeInField('abc')
    expect(await save()).toBe(false)
    expect(field().value).toBe('abc')
    expect(g.error?.message).toContain('not in the graph yet')
    expect(holds()).toBe(true)
  })

  it('a value refused on the spot leaves nothing unsaved', async () => {
    await openGraph()
    commit.mockImplementation(() => false)
    await typeInField(' ')
    await act(async () => field().blur())
    await turn()
    expect(field().value).toBe('old')
    expect(bit).toBe(false)
    expect(holds()).toBe(false)
  })

  it('a second request while one runs gets its answer, with one save', async () => {
    await openGraph()
    await edit()
    let finish!: (a: Answer) => void
    request.mockImplementation((method) => (method === 'PUT' ? new Promise((r) => (finish = r)) : Promise.resolve({ status: 500, body: {} })))
    const first = await startSave()
    const second = await startSave()
    await act(async () => finish(saved))
    expect(await finishSave(first.answer)).toBe(true)
    expect(await finishSave(second.answer)).toBe(true)
    expect(saves()).toHaveLength(1)
  })

  it('a field the engine refuses keeps the app open without saving', async () => {
    await openGraph()
    await edit()
    commit.mockImplementation((text) => g.applyOps([{ op: 'rename_node', id: 'a', new_id: text }], { quiet: true }).then((r) => r.ok))
    request.mockResolvedValue({ status: 422, body: { error: { code: 'E', message: 'no' }, detail: { code: 'E', message: 'no', op_index: 0 } } })
    await typeInField('typed')
    expect(await save()).toBe(false)
    expect(saves()).toHaveLength(0)
    expect(refused).toHaveBeenCalledTimes(1)
  })

  it('an edit that still waits for a confirmation keeps the app open', async () => {
    await openGraph()
    await edit()
    document.body.insertAdjacentHTML('beforeend', '<div data-unsaved></div>')
    expect(await save()).toBe(false)
    expect(saves()).toHaveLength(0)
  })
})

// roadmap: F2.1 #547 - Save and Save and run wait for a change still on its way to the engine.
describe('Save and Save and run with a change on its way', () => {
  const edited = { ...open, text: open.text + '# renamed\n' }
  const heldEngine = () => {
    let release!: (a: Answer) => void
    request.mockImplementation((method, path) =>
      path === '/graphs/edit' ? new Promise((r) => (release = r)) : Promise.resolve(method === 'PUT' ? saved : path === '/runs' ? { status: 202, body: { run_id: 'r1' } } : { status: 500, body: {} }),
    )
    return async (a: Answer) => {
      await vi.waitFor(() => expect(release, 'the edit was not sent').toBeTypeOf('function'))
      await act(async () => release(a))
    }
  }
  const runs = () => request.mock.calls.filter(([, path]) => path === '/runs')
  const sendEdit = () => act(async () => void g.applyOps([{ op: 'rename_node', id: 'a', new_id: 'b' }], { quiet: true }))

  it('Save writes the change once the engine has answered', async () => {
    await openGraph()
    const answer = heldEngine()
    await sendEdit()
    let done!: Promise<void>
    await act(async () => void (done = g.save()))
    expect(saves()).toHaveLength(0)
    await answer({ status: 200, body: edited })
    await act(() => done)
    expect(saves()).toHaveLength(1)
    expect(saves()[0]![2]).toMatchObject({ text: edited.text })
  })

  it('Save and run runs the file with the change, though the graph was clean before', async () => {
    await openGraph()
    const answer = heldEngine()
    await sendEdit()
    let done!: Promise<string | null>
    await act(async () => void (done = g.saveAndRun([])))
    expect(runs()).toHaveLength(0)
    await answer({ status: 200, body: edited })
    await act(async () => void (await done))
    expect(g.error).toBeNull()
    expect(await done).toBe('r1')
    expect(saves()[0]![2]).toMatchObject({ text: edited.text })
    expect(runs()).toHaveLength(1)
  })

  it('Save and run starts nothing when the change is refused', async () => {
    await openGraph()
    const answer = heldEngine()
    await sendEdit()
    let done!: Promise<string | null>
    await act(async () => void (done = g.saveAndRun([])))
    await answer({ status: 422, body: { error: { code: 'E', message: 'no' }, detail: { code: 'E', message: 'no', op_index: 0 } } })
    expect(await act(() => done)).toBeNull()
    expect(saves()).toHaveLength(0)
    expect(runs()).toHaveLength(0)
    expect(g.error?.message).toContain('not in the graph yet')
  })

  it('a second Save and run while the first waits starts once', async () => {
    await openGraph()
    const answer = heldEngine()
    await sendEdit()
    let first!: Promise<string | null>
    let second!: Promise<string | null>
    await act(async () => {
      first = g.saveAndRun([])
      second = g.saveAndRun([])
    })
    await answer({ status: 200, body: edited })
    await act(async () => void (await Promise.all([first, second])))
    expect(saves()).toHaveLength(1)
    expect(runs()).toHaveLength(1)
  })
})
