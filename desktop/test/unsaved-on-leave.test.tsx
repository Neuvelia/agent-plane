// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { TextCommit } from '../src/editor/inspector/TextCommit'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'

// The renderer half of "unsaved edits survive close and reload" (F2.1 requirement 18):
// when the page cancels its unload, and what "Save" in main's question does.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

type Answer = { status: number; body: unknown }
const saved: Answer = { status: 200, body: { hash: 'h2' } }

let root: Root
let g: GraphDocument
let saveBeforeLeave: () => Promise<boolean>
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
  Object.assign(window, {
    agentplane: {
      request,
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
      openGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }),
      newGraph: async () => ({ ok: true, grant: 'n', label: 'new.yaml' }),
      onSaveBeforeLeave: (handler: () => Promise<boolean>) => {
        saveBeforeLeave = handler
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

  it('with a changed draft, until it is saved [F2.1-AC1]', async () => {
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
