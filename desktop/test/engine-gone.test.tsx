// @vitest-environment jsdom
// With the engine gone, no click fails in silence or leaves a button disabled (#506). A graph the
// restarted engine did not take back keeps its text and says that it can no longer be saved (#505).
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { decide } from '../src/api'
import { bridgeMessage } from '../src/engine'
import { EditorScreen } from '../src/editor/EditorScreen'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'
import type { EngineStateName } from '../src/types'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, ResizeObserver: class { observe() {} unobserve() {} disconnect() {} } })

const rejected = () => Promise.reject(new Error("Error invoking remote method 'ap:openGraph': Error: the agentplane sidecar is not running"))
const request = vi.fn()
const openGraph = vi.fn()
let engine: (s: EngineStateName) => void
let lose: (grants: string[]) => void
let root: Root
let host: HTMLDivElement
let g: GraphDocument
let saveBeforeLeave: () => Promise<boolean>

function Probe({ screen }: { screen: boolean }) {
  g = useGraphDocument()
  return screen ? createElement(EditorScreen, { g }) : null
}

beforeEach(async () => {
  request.mockReset().mockImplementation(async (_m: string, path: string) => (path === '/graphs/open' ? { status: 200, body: open } : { status: 500, body: {} }))
  openGraph.mockReset().mockResolvedValue({ ok: true, grant: 'g', label: 'a.yaml' })
  const listeners = new Set<(s: EngineStateName) => void>()
  engine = (s) => listeners.forEach((l) => l(s))
  const lost = new Set<(grants: string[]) => void>()
  lose = (grants) => lost.forEach((l) => l(grants))
  Object.assign(window, {
    agentplane: {
      request,
      openGraph,
      newGraph: rejected,
      openRecentGraph: rejected,
      recentGraphs: async () => [],
      closeGraph: rejected,
      touchRecent: rejected,
      setUnsaved: () => undefined,
      onSaveBeforeLeave: (handler: () => Promise<boolean>) => ((saveBeforeLeave = handler), () => undefined),
      onEngineState: (l: (s: EngineStateName) => void) => (listeners.add(l), () => void listeners.delete(l)),
      onGraphsLost: (l: (grants: string[]) => void) => (lost.add(l), () => void lost.delete(l)),
    },
  })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

const mount = (screen = false) => act(async () => root.render(createElement(Probe, { screen })))
const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)))
const run = async (action: () => unknown) => {
  await act(async () => void action())
  await turn()
}
const plain = (kind: string) => {
  expect(g.error?.kind).toBe(kind)
  expect(g.error?.message).toContain('the app could not reach its engine')
  expect(g.error?.message).not.toMatch(/remote method|sidecar/)
  expect(g.busy).toBeNull()
}

describe('a rejected bridge call in the editor', () => {
  it.each([
    ['openGraph', () => (openGraph.mockImplementation(rejected), g.open())],
    ['newGraph', () => g.create()],
    ['openRecentGraph', () => g.openRecent('1')],
  ])('%s becomes a visible error', async (_name, action) => {
    await mount()
    await run(action)
    plain('open')
  })

  it('openDocument becomes a visible error and Open is enabled again', async () => {
    request.mockImplementation(rejected)
    await mount(true)
    await run(() => g.open())
    plain('open')
    expect(host.querySelector<HTMLButtonElement>('[data-testid="editor-open"]')!.disabled).toBe(false)
    expect(host.querySelector('[data-testid="editor-error"]')!.textContent).toContain('could not be opened')
  })

  it('save, run and reload clear busy and report; Save on the way out answers no', async () => {
    await mount()
    await run(() => g.open())
    await run(() => g.type(open.text + '# typed\n'))
    request.mockImplementation(rejected)
    await run(() => g.save())
    plain('save')
    let left: boolean | undefined
    await run(async () => (left = await saveBeforeLeave()))
    expect(left).toBe(false)
    await run(() => g.reload())
    plain('open')
    expect(g.doc!.draft).toContain('# typed')
  })

  it('drops the advice to restart once the engine runs again, and keeps other errors', async () => {
    await mount()
    openGraph.mockImplementation(rejected)
    await run(() => g.open())
    await run(() => (engine('starting'), engine('running')))
    expect(g.error).toBeNull()
    openGraph.mockResolvedValue({ ok: false, code: 'not_found', message: 'that graph is gone' })
    await run(() => g.open())
    await run(() => (engine('starting'), engine('running')))
    expect(g.error?.message).toBe('that graph is gone')
  })

  it('a decision that cannot be sent answers with the reason', async () => {
    request.mockImplementation(rejected)
    await expect(decide('r', 'n', true, '')).resolves.toMatchObject({ message: expect.stringContaining('could not reach') })
    expect(bridgeMessage(new Error('a reason from the engine'))).toBe('a reason from the engine')
  })
})

describe('an open graph the restarted engine did not take back', () => {
  const banner = () => host.querySelector('[data-testid="graph-disconnected"]')

  it('a graph that came back is not cut off, and saves (#505)', async () => {
    await mount(true)
    await run(() => g.open())
    await run(() => g.type(open.text + '# typed\n'))
    await run(() => engine('stopped'))
    await run(() => (engine('starting'), lose(['another graph']), engine('running')))
    expect(banner()).toBeNull()
    // Only the save is answered with a hash: the check of the typed text may be made at any moment from here.
    const answer = request.getMockImplementation()!
    request.mockImplementation(async (method, path) => (path === '/graphs/save' ? { status: 200, body: { hash: 'h2' } } : answer(method, path)))
    await run(() => g.save())
    await vi.waitFor(() => expect(g.doc!.savedText).toBe(open.text + '# typed\n'))
    expect(request).toHaveBeenCalledWith('PUT', '/graphs/save', { grant: 'g', base_hash: open.hash, text: open.text + '# typed\n' })
  })

  it('keeps the unsaved text, says it cannot be saved and copies it', async () => {
    const writeText = vi.fn(async (_text: string) => undefined)
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    await mount(true)
    await run(() => g.open())
    await run(() => g.type(open.text + '# typed\n'))
    expect(banner()).toBeNull()
    await run(() => engine('stopped'))
    expect(banner()).toBeNull()
    await run(() => (engine('starting'), lose(['g']), engine('running')))
    expect(banner()!.textContent).toContain('cannot be saved')
    expect(g.doc!.draft).toBe(open.text + '# typed\n')
    await run(() => host.querySelector<HTMLButtonElement>('[data-testid="graph-copy"]')!.click())
    expect(writeText).toHaveBeenCalledWith(open.text + '# typed\n')
    expect(banner()!.textContent).toContain('Copied.')
  })

  it('a clean one is told to open the file again, and a graph opened afterwards is not', async () => {
    await mount(true)
    await run(() => g.open())
    await run(() => (engine('starting'), lose(['g'])))
    expect(banner()!.textContent).toContain('Open the file again')
    expect(banner()!.querySelector('button')).toBeNull()
    openGraph.mockResolvedValue({ ok: true, grant: 'g2', label: 'a.yaml' })
    await run(() => engine('running'))
    await run(() => g.open())
    expect(banner()).toBeNull()
  })
})

describe('what the wiring around an open graph does', () => {
  it('an action that fails after Discard is reported', async () => {
    await mount()
    await run(() => g.open())
    await run(() => g.type(open.text + '# typed\n'))
    openGraph.mockImplementation(rejected)
    await run(() => g.open())
    await run(() => g.discardAndLeave())
    plain('open')
  })

  it('a check that could not be made is made again once the engine is back', async () => {
    await mount()
    await run(() => g.open())
    request.mockImplementation(rejected)
    await run(() => g.type(open.text + '# typed\n'))
    await act(() => new Promise<void>((r) => setTimeout(r, 400)))
    expect(g.doc!.analysis.unreachable).toBe(true)
    request.mockClear()
    await run(() => (engine('stopped'), engine('running')))
    await act(() => new Promise<void>((r) => setTimeout(r, 400)))
    expect(request).toHaveBeenCalledWith('POST', '/graphs/validate', expect.anything())
  })
})
