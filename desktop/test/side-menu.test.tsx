// @vitest-environment jsdom
import { act, type ReactNode } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ExpandMenu, SidebarStateProvider } from '../src/sidebarState'
import { Sidebar } from '../src/ui/shell'

let host: HTMLElement
let root: Root
const mount = (children: ReactNode) => act(async () => root.render(<SidebarStateProvider>{children}</SidebarStateProvider>))
const shell = (
  <>
    <Sidebar title="Home" entries={[{ id: 'inbox', icon: 'home', label: 'nav.inbox' }]} deferred={[]} projects={<input data-testid="search" />} />
    <main>
      <ExpandMenu />
    </main>
  </>
)
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const panel = () => host.querySelector<HTMLElement>('.side-panel')!
const toggle = () => act(async () => q('side-toggle')!.click())

beforeEach(() => {
  ;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
  localStorage.clear()
  host = document.body.appendChild(document.createElement('div'))
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
  vi.restoreAllMocks()
})

describe('side menu', () => {
  it('collapses to the icon rail, moves the button and the focus to the content, and opens again [F2.5j-AC4]', async () => {
    await mount(shell)
    const search = q('search')
    expect(panel().hasAttribute('inert')).toBe(false)
    await toggle()
    expect(panel().hasAttribute('inert')).toBe(true)
    expect(q('nav-inbox')).not.toBeNull()
    // The other place of the button is there for the slide only: it cannot be reached.
    expect(host.querySelectorAll('.side-toggle')).toHaveLength(2)
    expect(host.querySelectorAll('[inert] [data-testid="side-toggle"]')).toHaveLength(0)
    expect(host.querySelector('main')!.contains(document.activeElement)).toBe(true)
    await toggle()
    expect(panel().hasAttribute('inert')).toBe(false)
    expect(panel().contains(document.activeElement)).toBe(true)
    expect(q('search')).toBe(search)
  })
  it('remembers the choice for the next start [F2.5j-AC4]', async () => {
    await mount(shell)
    await toggle()
    await act(async () => root.unmount())
    root = createRoot(host)
    await mount(shell)
    expect(panel().hasAttribute('inert')).toBe(true)
    expect(host.contains(document.activeElement)).toBe(false)
  })
  it('starts open and still collapses when storage is unavailable', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('denied') })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('denied') })
    await mount(shell)
    expect(panel().hasAttribute('inert')).toBe(false)
    await toggle()
    expect(panel().hasAttribute('inert')).toBe(true)
  })
})
