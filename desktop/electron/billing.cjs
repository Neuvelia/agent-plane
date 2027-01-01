'use strict'
// Links to the providers' billing pages (F3.10b, ADR-0108). This closed table is
// the only source of an address: the renderer passes a provider ID, and nothing
// else can add or change an entry. Tarmind requests none of these addresses; the
// system browser opens one when the person clicks. Looked up on 2027-01-01:
// each entry names its source. Correct an outdated address here.
const BILLING_PAGES = Object.freeze({
  // openrouter.ai/docs/faq and docs/api_reference/limits, read as search extracts
  openrouter: 'https://openrouter.ai/settings/credits',
  // DeepSeek's npm package @deepseek-ai/dsh-deepseek-account, src/index.ts (topUpUrl)
  deepseek: 'https://platform.deepseek.com/top_up',
  // docs.x.ai and docs.grok.com/console/billing, read as search extracts: they name
  // the console's Billing section but no address for it, so this is the console itself
  xai: 'https://console.x.ai/',
  // platform.claude.com/docs/en/about-claude/api-credits-for-subscribers
  anthropic: 'https://platform.claude.com/spending/billing',
  // NOT CONFIRMED by OpenAI's documentation: help.openai.com article 8264644 names
  // the "API billing overview"; the address is from posts on community.openai.com
  openai: 'https://platform.openai.com/settings/organization/billing/overview',
  // aistudio.google.com/docs/verification, read as a search extract
  gemini: 'https://aistudio.google.com/billing',
})

/** Opens the page of a known provider; answers whether the system took the address. */
function createBillingLinks({ openExternal }) {
  return {
    async open(provider) {
      if (typeof provider !== 'string' || !Object.hasOwn(BILLING_PAGES, provider)) return false
      try {
        await openExternal(BILLING_PAGES[provider])
        return true
      } catch {
        return false
      }
    },
  }
}

module.exports = { BILLING_PAGES, createBillingLinks }
