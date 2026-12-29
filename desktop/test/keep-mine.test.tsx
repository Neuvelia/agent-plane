// @vitest-environment jsdom
// #553: "Keep mine" pressed again while its save runs must not send a second write,
// which would be refused and leave a conflict that does not exist.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import open from './fixtures/graph-open-empty.json'
import { EditorScreen } from '../src/editor/EditorScreen'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, ResizeObserver: class { observe() {} unobserve() {} disconnect() {} } })

type Answer = { status: number; body: unknown }

let root: Root
let host: HTMLDivElement
let g: GraphDocument
/** The file: a write from another hash than this one is a conflict, as in the engine. */
let disk: string
let writes: (string | null)[]
/** The text of the file, once written. */
let written: string
/** Writes and stats not yet let through. */
let held: (() => void)[]
let hold: boolean
let reads: number

const wait = () => (hold ? new Promise<void>((go) => held.push(go)) : Promise.resolve())

async function request(method: string, path: string, body: { base_hash: string | null; text: string }): Promise<Answer> {
  if (method === 'PUT') {
    writes.push(body.base_hash)
    await wait()
    if (body.base_hash !== disk) return { status: 409, body: { error: { code: 'conflict', message: 'changed' }, current_hash: disk } }
    disk = `written-${writes.length}`
    written = body.text
    return { status: 200, body: { hash: disk } }
  }
  if (path === '/graphs/stat') {
    await wait()
    return { status: 200, body: { exists: true, hash: disk } }
  }
  if (path === '/graphs/open') return ++reads, { status: 200, body: open }
  return { status: 500, body: {} }
}

function Probe() {
  g = useGraphDocument()
  return createElement(EditorScreen, { g })
}

beforeEach(async () => {
  disk = open.hash
  writes = []
  held = []
  hold = false
  reads = 0
  Object.assign(window, {
    tarmind: {
      request,
      openGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }),
      newGraph: async () => ({ ok: true, grant: 'n', label: 'new.yaml' }),
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
    },
  })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
  await act(async () => root.render(createElement(Probe)))
  await act(async () => g.open())
  // The file changes outside, and a save finds out.
  disk = 'theirs'
  await act(async () => g.type(`${open.text}# mine\n`))
  await act(async () => g.save())
  expect(banner()).not.toBeNull()
  writes = []
  reads = 0
  hold = true
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

const banner = () => host.querySelector('[data-testid="conflict-banner"]')
const button = (id: 'keep-mine' | 'reload') => host.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!
const press = (id: 'keep-mine' | 'reload') => act(async () => button(id).click())
const sent = (n: number) => act(() => vi.waitFor(() => expect(writes).toHaveLength(n)))
const release = () => act(async () => held.splice(0).forEach((go) => go()))

describe('Keep mine', () => {
  it('pressed twice sends one write and leaves no conflict', async () => {
    await press('keep-mine')
    await press('keep-mine')
    await sent(1)
    await release()
    expect(writes).toEqual(['theirs'])
    expect(banner()).toBeNull()
    expect(g.error).toBeNull()
  })

  it('asked twice before the screen follows is written once', async () => {
    await act(async () => void [g.keepMine(), g.keepMine()])
    await sent(1)
    await release()
    expect(writes).toEqual(['theirs'])
    expect(banner()).toBeNull()
  })

  it('and Reload are off while its write runs, and keep the focus', async () => {
    button('keep-mine').focus()
    await press('keep-mine')
    await sent(1)
    expect(button('keep-mine').getAttribute('aria-disabled')).toBe('true')
    expect(button('reload').getAttribute('aria-disabled')).toBe('true')
    expect(document.activeElement).toBe(button('keep-mine'))
    await press('reload')
    expect(reads).toBe(0)
    await release()
  })

  it('shows a conflict with a newer change, and works again', async () => {
    await press('keep-mine')
    await sent(1)
    disk = 'theirs-again'
    await release()
    expect(banner()).not.toBeNull()
    expect(button('keep-mine').hasAttribute('aria-disabled')).toBe(false)
    await press('keep-mine')
    await sent(2)
    await release()
    expect(writes).toEqual(['theirs', 'theirs-again'])
    expect(banner()).toBeNull()
  })

  it('over a file that appeared under a new graph asks for its hash once and writes once', async () => {
    hold = false
    await act(async () => g.create())
    await act(async () => g.discardAndLeave())
    await act(async () => void window.dispatchEvent(new Event('focus')))
    await act(() => vi.waitFor(() => expect(g.doc?.conflict?.kind).toBe('exists')))
    hold = true
    await press('keep-mine')
    await press('keep-mine')
    expect(button('keep-mine').getAttribute('aria-disabled')).toBe('true')
    expect(held).toHaveLength(1)
    await release()
    await sent(1)
    await release()
    expect(writes).toEqual(['theirs'])
    expect(banner()).toBeNull()
  })

  it('followed by Save writes once', async () => {
    await press('keep-mine')
    let save!: Promise<void>
    await act(async () => void (save = g.save()))
    await sent(1)
    await release()
    await act(() => save)
    expect(writes).toEqual(['theirs'])
    expect(banner()).toBeNull()
  })

  it('asked again after more typing: a Save that joins it writes the newer text', async () => {
    await act(async () => void g.keepMine())
    await sent(1)
    await act(async () => g.type(`${open.text}# newer\n`))
    let save!: Promise<void>
    await act(async () => {
      void g.keepMine()
      save = g.save()
    })
    await release()
    await sent(2)
    await release()
    await act(() => save)
    expect(writes).toEqual(['theirs', 'written-1'])
    expect(written).toBe(`${open.text}# newer\n`)
    expect(banner()).toBeNull()
  })
})
