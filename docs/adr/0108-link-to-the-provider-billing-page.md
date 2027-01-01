# ADR-0108 - A link to the provider's billing page instead of an API balance

**Status:** accepted (owner, 2027-01-01, #759 D1 = C). Implemented; two addresses are still to be confirmed (see "Addresses")
**Date:** 2026-12-31
**Feature:** F3.10b (issue #759)

## Context

F3.10b asked for the remaining balance of a provider's API account. On 2026-12-31 the owner kept it in Phase 3. The
research below showed the price: Tarmind itself would send a person's key over the internet, which it does nowhere today,
and only people with an OpenRouter or DeepSeek account would gain. None of the providers behind the Claude Code, Codex,
Gemini and Grok adapters has a balance that could be read with an acceptable key. The providers have
billing pages of their own.

## Decision

1. **Tarmind shows no balance and sends no provider key.** No command, route, setting or screen reads or shows one.
2. **It offers a link to the provider's billing page**, in the desktop settings. F3.10b stays in Phase 3 with this content.
3. **The links are fixed.** A closed table in the desktop's main process holds one `https` address per known provider:
   OpenRouter, DeepSeek, xAI, Anthropic, OpenAI and Gemini. The page passes only the provider's ID. No graph, setting,
   run output or provider answer can add or change an address. An unknown ID opens nothing.
4. **Only the person opens it.** A click opens the address in the system browser. Tarmind makes no request of its own, not
   even to check the address, and adds nothing to it. What the browser sends is between the person and the provider.

Nothing else changes: no secret is read, and no event, log or stored file is written.

## Alternatives considered

### A: show nothing

No work. A person then has to find the page alone.

### B: read the balance on request (rejected)

The researched design: `tarmind balance` and a route of `serve` send one `GET` to a fixed host after consent, with a key
from a secret reference; no redirect, proxy, retry or background read; an unread balance is unknown, never 0. It would have
covered OpenRouter and DeepSeek. What the providers document (official pages, read on 2026-12-31; no API was called):

| Provider | Balance by API | Key it needs |
| --- | --- | --- |
| [OpenRouter](https://openrouter.ai/docs/api/api-reference/credits/get-credits) | yes, credits minus usage | a management key; [Billing: Read Only](https://openrouter.ai/docs/guides/overview/auth/fine-grained-management-keys.md) is the narrowest. Others can create and delete keys |
| [DeepSeek](https://api-docs.deepseek.com/api/get-user-balance) | yes, per currency | the ordinary key, which also pays for model calls |
| [xAI](https://docs.grok.com/developers/rest-api-reference/management/billing) | yes | a management key that also manages API keys, on an API that can top up the account |
| [Anthropic](https://platform.claude.com/docs/en/manage-claude/usage-cost-api) | no, only spend | an Admin API credential |
| [OpenAI](https://developers.openai.com/api/docs/guides/admin-apis.md) | none found, only spend | an Admin API key |
| [Gemini](https://aistudio.google.com/docs/billing) | none found | - |

Reasons against it:

- It is the engine's first outgoing connection with a key, for a number that is one click away.
- `serve` would keep the key in memory while it runs, because it needs the value to mask it in runs. Masking hides the
  value in recorded output. It does not stop a command that runs as the same user from reading the key or sending it
  elsewhere.
- Tarmind cannot check how much a given key allows.
- Most people would see "unknown", and two provider formats can change without notice.

## Consequences

- No new trust boundary and no key for billing. ADR-0029 and ADR-0062 do not change.
- The desktop opens the system browser for the first time. The closed table keeps that from becoming a way to open any
  address.
- A person sees the balance only after signing in at the provider.
- An address can become outdated. It is then corrected in the table.

## Criteria and plan

There is no separate spec; this ADR holds the criteria, and the registry has the same two.

| Criterion | Content | Tests |
| --- | --- | --- |
| F3.10b-AC1 | The desktop offers a link to the billing page of each known provider. It opens only on a click, and only a fixed `https` address from the table | vitest: each ID opens exactly its address; an unknown ID, an address or any other value opens nothing |
| F3.10b-AC2 | Tarmind shows no balance, reads no provider key for this and makes no request | vitest: showing the links and a click make no request and no call to the engine |

One pull request: the table, the link and the tests. Its author looks up each address on the provider's own site and notes
the date in the table.

## Addresses

The table is `desktop/electron/billing.cjs`; the links are on the Agents page of Settings. Looked up on 2027-01-01. The
build environment could open only Anthropic's site, so most sources were read as search extracts of the official pages.

| Provider | Address | Source |
| --- | --- | --- |
| Anthropic | `https://platform.claude.com/spending/billing` | [its documentation](https://platform.claude.com/docs/en/about-claude/api-credits-for-subscribers), read directly |
| DeepSeek | `https://platform.deepseek.com/top_up` | `topUpUrl` in the source of its npm package `@deepseek-ai/dsh-deepseek-account`, read directly |
| OpenRouter | `https://openrouter.ai/settings/credits` | [its FAQ](https://openrouter.ai/docs/faq) and [limits page](https://openrouter.ai/docs/api_reference/limits), search extract |
| Gemini | `https://aistudio.google.com/billing` | [its verification page](https://aistudio.google.com/docs/verification), search extract |
| xAI | `https://console.x.ai/` | [its billing page](https://docs.x.ai/docs/key-information/billing), search extract: it names the console's Billing section and no address for it. The link opens the console and the row says to choose Billing there |
| OpenAI | `https://platform.openai.com/settings/organization/billing/` | **not confirmed by an OpenAI documentation page**. Second-hand: the text of an OpenAI API error (`credit_balance_exhausted`) quoted in [the CI comment of a public pull request](https://github.com/voice0726/react-app-playground/pull/280). [OpenAI's help article](https://help.openai.com/en/articles/8264644-setting-up-and-managing-prepaid-api-billing) names the "API billing overview"; its link could not be read |
