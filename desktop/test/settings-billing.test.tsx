// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Settings } from '../src/settings'
import { BILLING_PROVIDERS, BillingLinks } from '../src/settings/billing'
import { createBridge } from '../src/storybook/bridge'
import { ThemeProvider } from '../src/theme'

// Settings, Agents: links to the providers' billing pages (F3.10b, ADR-0108).
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

let root: Root
let host: HTMLDivElement
const openBillingPage = vi.fn<(provider: string) => Promise<boolean>>()
/** Every bridge method called, by name: a click may reach openBillingPage only. */
let called: string[]
const fetch = vi.fn()

beforeEach(() => {
  called = []
  openBillingPage.mockReset().mockResolvedValue(true)
  const bridge = { ...createBridge({ runs: [] }), openBillingPage }
  window.tarmind = new Proxy(bridge, {
    get: (target, name, receiver) => {
      called.push(String(name))
      return Reflect.get(target, name, receiver)
    },
  })
  vi.stubGlobal('fetch', fetch)
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  vi.unstubAllGlobals()
  fetch.mockReset()
})

const q = (testId: string) => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)
const click = (testId: string) => act(async () => q(testId)!.click())

describe('billing page links', () => {
  it('each link passes its provider ID, on a click and not before [F3.10b-AC1]', async () => {
    await act(async () => root.render(<BillingLinks />))
    expect(openBillingPage).not.toHaveBeenCalled()
    for (const { id } of BILLING_PROVIDERS) await click(`billing-open-${id}`)
    expect(openBillingPage.mock.calls).toEqual(BILLING_PROVIDERS.map(({ id }) => [id]))
  })

  it('are on the Agents page and name their provider [F3.10b-AC1]', async () => {
    await act(async () => root.render(<ThemeProvider initialChoice="dark"><Settings initialGroup="agents" /></ThemeProvider>))
    expect(q('billing-open-deepseek')!.getAttribute('aria-label')).toBe('Open the DeepSeek billing page in your browser')
    expect(q('settings-billing')!.querySelector('a')).toBeNull()
  })

  it('the xAI button says that it opens the console and is described by its hint [F3.10b-AC1]', async () => {
    await act(async () => root.render(<BillingLinks />))
    const button = q('billing-open-xai')!
    expect(button.getAttribute('aria-label')).toBe('Open the xAI console in your browser')
    expect(document.getElementById(button.getAttribute('aria-describedby')!)!.textContent).toBe('Opens the xAI console. Choose Billing there.')
    expect(q('billing-open-openai')!.hasAttribute('aria-describedby')).toBe(false)
  })

  it('showing them calls nothing, and a click neither the engine nor the network [F3.10b-AC2]', async () => {
    await act(async () => root.render(<BillingLinks />))
    expect(called).toEqual([])
    await click('billing-open-openai')
    expect(called).toEqual(['openBillingPage'])
    expect(fetch).not.toHaveBeenCalled()
  })

  it.each([
    ['answers that nothing was opened', async () => false],
    ['does not answer', async () => Promise.reject(new Error('gone'))],
  ])('says so at the row when main %s, until the next click [F3.10b-AC1]', async (_name, answer) => {
    openBillingPage.mockImplementationOnce(answer)
    await act(async () => root.render(<BillingLinks />))
    await click('billing-open-gemini')
    expect(q('billing-failed-gemini')!.textContent).toBe("Your browser couldn't be opened.")
    expect(q('billing-failed-openai')).toBeNull()
    await click('billing-open-gemini')
    expect(q('billing-failed-gemini')).toBeNull()
  })
})
