// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from '../src/i18n/context'
import { AboutPane } from '../src/settings/about'

// #239: a screen reader announces additions to a live region. Clicking Copy diagnostics twice
// with the same result must add a new node each time, not leave the same text in place.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}

let root: Root | undefined

afterEach(() => {
  act(() => root?.unmount())
  root = undefined
  document.body.innerHTML = ''
  vi.unstubAllGlobals()
})

async function mountAbout(writeText: (text: string) => Promise<void>): Promise<HTMLElement> {
  globalThis.IS_REACT_ACT_ENVIRONMENT = true
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  Object.assign(window, { agentplane: { request: async () => ({ status: 404, body: null }), subscribe: () => () => undefined } })
  const host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
  await act(async () => root?.render(<I18nProvider locale="en"><AboutPane view={{ state: 'disconnected' }} /></I18nProvider>))
  return host
}

async function clickCopy(host: HTMLElement): Promise<Element | null> {
  await act(async () => host.querySelector<HTMLElement>('[data-testid="about-copy"]')?.click())
  return host.querySelector('[data-testid="about-copy-result"]')?.firstElementChild ?? null
}

describe('Copy diagnostics announcement (#239)', () => {
  it('adds a new result node on each click, even when the text repeats', async () => {
    const host = await mountAbout(async () => undefined)
    const region = host.querySelector('[data-testid="about-copy-result"]')
    expect(region?.getAttribute('role')).toBe('status')
    expect(region?.textContent).toBe('')
    const first = await clickCopy(host)
    const second = await clickCopy(host)
    expect(first?.textContent).toBe('Diagnostics copied to the clipboard.')
    expect(second?.textContent).toBe(first?.textContent)
    expect(second).not.toBe(first)
    expect(first?.isConnected).toBe(false)
  })

  it('adds a new node for a repeated copy failure as well', async () => {
    const host = await mountAbout(async () => Promise.reject(new Error('denied')))
    const first = await clickCopy(host)
    const second = await clickCopy(host)
    expect(second?.textContent).toBe('Could not copy to the clipboard.')
    expect(second).not.toBe(first)
  })
})
