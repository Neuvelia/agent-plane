import { afterEach, describe, expect, it, vi } from 'vitest'
import { BILLING_PAGES, createBillingLinks } from '../electron/billing.cjs'
import { BILLING_PROVIDERS } from '../src/settings/billing'

// F3.10b (ADR-0108): main's closed table of billing pages. Written out again here,
// so a changed address is a deliberate change in two places.
const PAGES = {
  openrouter: 'https://openrouter.ai/settings/credits',
  deepseek: 'https://platform.deepseek.com/top_up',
  xai: 'https://console.x.ai/',
  anthropic: 'https://platform.claude.com/spending/billing',
  openai: 'https://platform.openai.com/settings/organization/billing/overview',
  gemini: 'https://aistudio.google.com/billing',
}

afterEach(() => vi.unstubAllGlobals())

describe('billing pages in main', () => {
  it.each(Object.entries(PAGES))('%s opens exactly its https address [F3.10b-AC1]', async (provider, address) => {
    const openExternal = vi.fn(async () => undefined)
    expect(await createBillingLinks({ openExternal }).open(provider)).toBe(true)
    expect(openExternal.mock.calls).toEqual([[address]])
    expect(new URL(address).protocol).toBe('https:')
  })

  it('the table is closed and holds the providers Settings lists, no others [F3.10b-AC1]', () => {
    expect(BILLING_PAGES).toEqual(PAGES)
    expect(Object.isFrozen(BILLING_PAGES)).toBe(true)
    expect(BILLING_PROVIDERS.map((p) => p.id).sort()).toEqual(Object.keys(PAGES).sort())
  })

  it.each([
    ['an unknown ID', 'mistral'],
    ['another letter case', 'OpenAI'],
    ['an address', 'https://example.com/'],
    ['an address of the table', PAGES.openai],
    ['an inherited name', 'constructor'],
    ['__proto__', '__proto__'],
    ['an empty text', ''],
    ['nothing', undefined],
    ['null', null],
    ['a number', 0],
    ['a list that reads as an ID', ['openai']],
    ['an object that reads as an ID', { toString: () => 'openai' }],
  ])('%s opens nothing [F3.10b-AC1]', async (_name, value) => {
    const openExternal = vi.fn(async () => undefined)
    expect(await createBillingLinks({ openExternal }).open(value)).toBe(false)
    expect(openExternal).not.toHaveBeenCalled()
  })

  it('answers false when the system cannot open the address [F3.10b-AC1]', async () => {
    const openExternal = async () => {
      throw new Error('no browser')
    }
    expect(await createBillingLinks({ openExternal }).open('openai')).toBe(false)
  })

  it('makes no request of its own [F3.10b-AC2]', async () => {
    const fetch = vi.fn()
    vi.stubGlobal('fetch', fetch)
    await createBillingLinks({ openExternal: async () => undefined }).open('openrouter')
    expect(fetch).not.toHaveBeenCalled()
  })
})
