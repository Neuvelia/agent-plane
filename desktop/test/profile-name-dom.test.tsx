// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from '../src/i18n/context'
import { ProfileNameProvider } from '../src/profileName'
import { GeneralGroup } from '../src/settings/groups'
import { ThemeProvider } from '../src/theme'
import { ProfileMenu } from '../src/ui/profileMenu'
import { Sidebar } from '../src/ui/shell'
import { Welcome } from '../src/welcome'
import recorded from './fixtures/capabilities-linux.json'

// F2.5h in a DOM (jsdom, as setup-dom.test.tsx): typing on the welcome screen and in Settings updates
// the sidebar row and the menu header in the same render, an empty field and clearing return the neutral fallback,
// and a new provider over the same storage is a reload.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const KEY = 'agentplane.profileName'
let root: Root
let host: HTMLDivElement
beforeEach(() => {
  localStorage.clear()
  Object.assign(window, { agentplane: { request: vi.fn().mockResolvedValue({ status: 200, body: recorded }) } })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const noop = () => undefined
interface Props {
  locale?: 'en' | 'pl'
  initialName?: string
  welcome?: boolean
  settings?: boolean
}
function Screen({ locale = 'en', initialName, welcome = false, settings = false }: Props) {
  return (
    <I18nProvider locale={locale}>
      <ThemeProvider initialChoice="dark">
        <ProfileNameProvider initialName={initialName}>
          <Sidebar entries={[]} deferred={[]} profile={<ProfileMenu appVersion="0.14.0" initial="open" onSettings={noop} onShortcuts={noop} onAbout={noop} />} />
          {welcome && <Welcome onCreate={noop} onOpen={noop} onSkip={noop} />}
          {settings && <GeneralGroup ring={null} onRingEnd={noop} />}
        </ProfileNameProvider>
      </ThemeProvider>
    </I18nProvider>
  )
}
const mount = (props: Props = {}) => act(async () => root.render(<Screen {...props} />))
const q = (testId: string) => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)!
/** Types into a controlled input the way a person does, so React sees the change. */
const type = (testId: string, text: string) =>
  act(() => {
    const input = q(testId) as HTMLInputElement
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, text)
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
const click = (testId: string) => act(() => void q(testId).click())
/** What the sidebar row and the menu header show right now. */
const shown = () => ({ row: q('profile').textContent, header: q('profile-menu-name').textContent, av: q('profile').querySelector('.av')!.textContent })

describe('welcome name row (F2.5h)', () => {
  it('is an optional row inside step 1: the step count and footer are unchanged [F2.5h-AC2]', async () => {
    await mount({ welcome: true })
    expect(q('welcome').dataset.step).toBe('welcome')
    expect(q('setup-step-welcome').contains(q('setup-name'))).toBe(true)
    expect(host.querySelectorAll('[data-testid^="setup-progress-"]').length).toBe(3)
    expect(q('setup-name-input').getAttribute('dir')).toBe('auto')
    expect(host.querySelector('[data-testid="setup-name-skip"]')).toBeNull()
    expect(q('setup-name').textContent).toContain('It stays on this computer.')
    expect(shown().header).toBe('Local user')
  })
  it('shows the typed name in the sidebar row and the menu header at once, and keeps it after a reload [F2.5h-AC2]', async () => {
    await mount({ welcome: true })
    await type('setup-name-input', 'ada lovelace')
    expect(shown()).toEqual({ row: 'ALada lovelaceLocal', header: 'ada lovelace', av: 'AL' })
    expect(localStorage.getItem(KEY)).toBe('ada lovelace')
    // Reload: a fresh provider over the same storage, no initial name.
    act(() => root.unmount())
    root = createRoot(host)
    await mount()
    expect(shown().header).toBe('ada lovelace')
    expect(shown().av).toBe('AL')
  })
  it('saves the normalised name while the field keeps what was typed, and tidies on blur [F2.5h-AC4]', async () => {
    await mount({ welcome: true })
    await type('setup-name-input', '  Ada \n  Lovelace  ')
    expect(localStorage.getItem(KEY)).toBe('Ada Lovelace')
    expect(shown().header).toBe('Ada Lovelace')
    await act(async () => void q('setup-name-input').dispatchEvent(new FocusEvent('focusout', { bubbles: true })))
    expect((q('setup-name-input') as HTMLInputElement).value).toBe('Ada Lovelace')
  })
  it('leaving the field empty and using Next or Skip setup keeps the neutral fallback [F2.5h-AC3]', async () => {
    await mount({ welcome: true })
    await click('setup-next')
    expect(q('welcome').dataset.step).toBe('agents')
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(shown().header).toBe('Local user')
    expect(q('profile').querySelector('.av svg')).not.toBeNull()
    await click('welcome-skip')
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(shown().header).toBe('Local user')
  })
  it('reopening setup with a saved name and pressing Next keeps the name [F2.5h-AC2]', async () => {
    localStorage.setItem(KEY, 'Ada Lovelace')
    await mount({ welcome: true })
    expect((q('setup-name-input') as HTMLInputElement).value).toBe('Ada Lovelace')
    await click('setup-next')
    expect(q('welcome').dataset.step).toBe('agents')
    expect(localStorage.getItem(KEY)).toBe('Ada Lovelace')
    expect(shown().header).toBe('Ada Lovelace')
  })
  it('Enter during IME composition does not leave the step [F2.5h-AC4]', async () => {
    await mount({ welcome: true })
    await act(async () => void q('setup-name-input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true, bubbles: true })))
    expect(q('welcome').dataset.step).toBe('welcome')
  })
  it('Enter in the field goes on and keeps the name; leaving it empty keeps the profile unset [F2.5h-AC3]', async () => {
    await mount({ welcome: true })
    await type('setup-name-input', 'Grace')
    await act(async () => void q('setup-name-input').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true })))
    expect(q('welcome').dataset.step).toBe('agents')
    expect(shown().header).toBe('Grace')
    act(() => root.unmount())
    localStorage.clear()
    root = createRoot(host)
    await mount({ welcome: true })
    await click('setup-next')
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(shown().header).toBe('Local user')
  })
  it('shows the fallback in Polish too [F2.5h-AC3]', async () => {
    await mount({ welcome: true, locale: 'pl' })
    expect(shown().header).toBe('Użytkownik lokalny')
    expect(q('setup-name').textContent).toContain('Jak mamy się do Ciebie zwracać?')
    await type('setup-name-input', 'Zoë Żółć')
    expect(shown().av).toBe('ZŻ')
    expect(shown().header).toBe('Zoë Żółć')
  })
  it('lasts for the session when storage throws, and never throws itself [F2.5h-AC4]', async () => {
    const blocked = () => {
      throw new Error('blocked')
    }
    vi.stubGlobal('localStorage', { getItem: blocked, setItem: blocked, removeItem: blocked })
    await mount({ welcome: true })
    expect(shown().header).toBe('Local user')
    await type('setup-name-input', 'Ada')
    expect(shown().header).toBe('Ada')
  })
})

describe('Settings profile name (F2.5h)', () => {
  it('edits the name, shown in the sidebar and the menu header as it is typed [F2.5h-AC5]', async () => {
    await mount({ settings: true, initialName: 'Ada Lovelace' })
    const input = q('settings-profile-name') as HTMLInputElement
    expect(input.value).toBe('Ada Lovelace')
    expect(input.getAttribute('dir')).toBe('auto')
    expect(input.placeholder).toBe('Local user')
    expect(host.querySelector(`label[for="${input.id}"]`)?.textContent).toBe('Profile name')
    await type('settings-profile-name', 'Grace Hopper')
    expect(shown()).toEqual({ row: 'GHGrace HopperLocal', header: 'Grace Hopper', av: 'GH' })
    expect(localStorage.getItem(KEY)).toBe('Grace Hopper')
  })
  it('returns the neutral fallback and removes the stored value when cleared [F2.5h-AC5]', async () => {
    await mount({ settings: true })
    await type('settings-profile-name', 'Grace')
    expect(localStorage.getItem(KEY)).toBe('Grace')
    await type('settings-profile-name', '   ')
    expect(localStorage.getItem(KEY)).toBeNull()
    expect(shown().header).toBe('Local user')
    expect(q('profile').querySelector('.av svg')).not.toBeNull()
  })
  it('applies the same limit as the welcome screen [F2.5h-AC4]', async () => {
    await mount({ settings: true })
    await type('settings-profile-name', 'x'.repeat(90))
    expect(localStorage.getItem(KEY)).toBe('x'.repeat(40))
  })
  it('is labelled and described in Polish', async () => {
    await mount({ settings: true, locale: 'pl' })
    const input = q('settings-profile-name') as HTMLInputElement
    expect(host.querySelector(`label[for="${input.id}"]`)?.textContent).toBe('Nazwa profilu')
    expect(input.placeholder).toBe('Użytkownik lokalny')
    expect(document.getElementById(input.getAttribute('aria-describedby')!)?.textContent).toContain('Zapisana tylko na tym komputerze')
  })
  it('shares one name with the welcome screen in the same tree [F2.5h-AC2]', async () => {
    await mount({ settings: true, welcome: true })
    await type('setup-name-input', 'Ada')
    expect((q('settings-profile-name') as HTMLInputElement).value).toBe('Ada')
    expect(shown().header).toBe('Ada')
  })
})
