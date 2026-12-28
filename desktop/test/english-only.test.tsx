// @vitest-environment jsdom
// ADR-0090: the desktop app is English only. One catalogue, no language choice.
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../src/App'
import { Settings } from '../src/settings'
import { createBridge } from '../src/storybook/bridge'
import { ThemeProvider } from '../src/theme'
import { ProfileMenu } from '../src/ui/profileMenu'
import { Welcome } from '../src/welcome'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true
const desktop = join(__dirname, '..')

let host: HTMLDivElement
let root: Root
beforeEach(() => {
  Object.assign(window, { agentplane: createBridge({ runs: [] }) })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  localStorage.clear()
  vi.unstubAllGlobals()
})

const render = (ui: React.ReactNode) => act(async () => root.render(<ThemeProvider>{ui}</ThemeProvider>))
const q = <T extends HTMLElement = HTMLElement>(testId: string) => host.querySelector<T>(`[data-testid="${testId}"]`)
const click = (testId: string) => act(async () => q(testId)!.click())
const noLanguageControl = () => {
  expect(host.querySelector('[data-testid*="lang"], [lang]')).toBeNull()
  expect(host.textContent).not.toMatch(/Language|Polski/)
}
const noop = () => undefined

// roadmap: F2.5c-AC3
describe('no language choice', () => {
  it('has one message catalogue', () => {
    expect(readdirSync(join(desktop, 'src', 'i18n')).sort()).toEqual(['en.ts', 'index.ts'])
  })
  it('[F2.5c-AC3] offers none in the profile menu', async () => {
    await render(<ProfileMenu appVersion="0.14.0" initial="open" onSettings={noop} onShortcuts={noop} onAbout={noop} />)
    expect(host.querySelectorAll('[aria-haspopup="menu"][role="menuitem"]')).toHaveLength(1)
    noLanguageControl()
  })
  it('[F2.5c-AC3] offers none in Settings', async () => {
    await render(<Settings />)
    expect(q('settings-theme-system')).not.toBeNull()
    noLanguageControl()
  })
  it('[F2.5c-AC3] offers none in setup', async () => {
    for (const step of ['welcome', 'agents', 'graph'] as const) {
      await render(<Welcome key={step} onCreate={noop} onOpen={noop} onSkip={noop} initialStep={step} />)
      expect(q('welcome-skip')).not.toBeNull()
      noLanguageControl()
    }
  })
})

describe('a language saved by an older version', () => {
  it('is ignored: the app starts in English on a Polish system', async () => {
    localStorage.setItem('agentplane.locale', 'pl')
    vi.stubGlobal('navigator', { language: 'pl-PL', languages: ['pl-PL'], platform: 'Linux x86_64', userAgent: 'Linux' })
    await render(<App />)
    expect(host.querySelector('h2')!.textContent).toBe('Welcome to Tarmind')
    await click('welcome-skip')
    expect(q('nav-new')!.textContent).toBe('New run')
    expect(localStorage.getItem('agentplane.locale')).toBe('pl')
  })
  it('the page declares itself English', () => {
    expect(readFileSync(join(desktop, 'index.html'), 'utf8')).toContain('<html lang="en">')
  })
})

// roadmap: F2.5c-AC3
describe('the profile menu with one submenu, by keyboard', () => {
  const focused = () => (document.activeElement as HTMLElement | null)?.dataset.testid
  const press = (key: string) => act(async () => void document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })))

  it('[F2.5c-AC3] opens Appearance with ArrowRight or Enter, closes it with ArrowLeft or Escape, then closes itself', async () => {
    await render(<ProfileMenu appVersion="0.14.0" onSettings={noop} onShortcuts={noop} onAbout={noop} />)
    await click('profile')
    expect(focused()).toBe('profile-settings')
    await press('ArrowDown')
    await press('ArrowDown')
    expect(focused()).toBe('profile-appearance')
    await press('ArrowRight')
    expect(focused()).toBe('profile-theme-system')
    await press('ArrowLeft')
    expect(focused()).toBe('profile-appearance')
    // Enter on a button is a click with no pointer (detail 0).
    await act(async () => void q('profile-appearance')!.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 })))
    expect(focused()).toBe('profile-theme-system')
    await press('Escape')
    expect(focused()).toBe('profile-appearance')
    await press('Escape')
    expect(focused()).toBe('profile')
    expect(q('profile')!.getAttribute('aria-expanded')).toBe('false')
  })
})
