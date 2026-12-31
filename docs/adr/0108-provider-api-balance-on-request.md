# ADR-0108 - Provider API balance, read only on request

**Status:** proposed
**Date:** 2026-12-31
**Feature:** F3.10b (issue #759)
**Amends when accepted:** ADR-0029 decision 1 (a second, separate use of the secret provider); ADR-0062 decisions 4
and 5 (one more kind of variable name that the desktop passes to the engine)
**Related:** ADR-0019 (loopback API), ADR-0025 (capability report), ADR-0058 (redaction of named variables), ADR-0066
(remote endpoint and consent), ADR-0076 (diagnostics bundle), ADR-0101 (login keys of Agent nodes)

## What the owner decided

The comment on #759 of 2026-12-31 quotes the owner: "tak balans API zostaje w fazie 3" (yes, the API balance stays in
Phase 3). That is all that is decided. The comment reads it as option B of D1 (built only for providers with a
documented balance API, the others show unknown); the box is not ticked.

**Everything else in this ADR is assumed, not confirmed by the owner:** option B itself, the providers, the kinds of
key, the command, the route, the limits and the plan.

## Context

F3.10b asks for the remaining balance of a provider's API account, with currency and time of reading, only on request.

Today Tarmind sends no provider key itself. An agent CLI gets its own key and talks to its provider. The HTTP client
of `internal/agent/model` (ADR-0066) is not wired to any command. With this feature the engine itself would send a
person's key over the internet. That is a new trust boundary.

### What the providers document

Official pages, read on 2026-12-31. No provider API was called.

| Provider | Remaining balance by API | Key it needs | What else that key may do |
| --- | --- | --- | --- |
| OpenRouter | yes: `GET https://openrouter.ai/api/v1/credits` returns `total_credits` and `total_usage`; the remainder is the difference, 1 credit is 1 USD | a management key, or a personal key made by an organization admin or owner | depends on the key: a Custom management key with only **Billing: Read Only** reads the balance, key metadata and existing credit purchases. A read/write management key also creates and deletes API keys and can buy credits when agent purchases are enabled. A personal inference key spends credits |
| DeepSeek | yes: `GET https://api.deepseek.com/user/balance` returns amounts as strings, per currency (`CNY`, `USD`) | the ordinary API key; no other kind is documented there | paid model calls, the same as in an agent CLI |
| xAI | yes: `GET /v1/billing/teams/{team_id}/prepaid/balance`, in USD cents | a management key and the team ID | create, change, rotate and delete API keys. The same API has routes that top up with the stored payment method and change spending limits. A key has an access list, but no read-only or billing-only kind is documented |
| Anthropic | no; the Usage and Cost API reports spend, not a balance | an Admin API credential | manage members, workspaces, invites and API keys; an individual account cannot create an Admin API key |
| OpenAI | none found; the Costs API reports spend | an Admin API key | invite users, manage projects and API keys, change spend limits |
| Gemini | none found; the billing page says balance management is done in AI Studio | - | - |

Pages:

- OpenRouter: [credits](https://openrouter.ai/docs/api/api-reference/credits/get-credits),
  [limits](https://openrouter.ai/docs/api/reference/limits),
  [management keys](https://openrouter.ai/docs/guides/overview/auth/management-api-keys),
  [fine-grained management keys](https://openrouter.ai/docs/guides/overview/auth/fine-grained-management-keys.md),
  [current key](https://openrouter.ai/docs/api/api-reference/api-keys/get-current-key)
- DeepSeek: [user balance](https://api-docs.deepseek.com/api/get-user-balance), [first call](https://api-docs.deepseek.com/)
- xAI (`docs.x.ai` redirects to `docs.grok.com`): [billing](https://docs.grok.com/developers/rest-api-reference/management/billing),
  [keys](https://docs.grok.com/developers/rest-api-reference/management/auth),
  [guide](https://docs.grok.com/developers/management-api-guide)
- Anthropic: [Usage and Cost API](https://platform.claude.com/docs/en/manage-claude/usage-cost-api),
  [Admin API](https://platform.claude.com/docs/en/manage-claude/admin-api)
- OpenAI: [Admin APIs](https://developers.openai.com/api/docs/guides/admin-apis.md),
  [billing help](https://help.openai.com/en/articles/10478918-api-billing-explained)
- Gemini: [billing](https://aistudio.google.com/docs/billing)

Not settled by the pages:

- The OpenRouter pages do not agree on personal keys: one accepts a key made by an owner, an example error says "Only
  management keys can perform this operation".
- OpenRouter also returns optional grant totals and does not say whether `total_credits` includes them.
- No field documented by OpenRouter tells whether a management key is read-only.
- The xAI page gives purchases a negative sign and does not explain the sign of the total.
- Cursor and GitHub Copilot were not researched. They are not in #759.

### Who would gain

None of the providers behind the Claude Code, Codex, Gemini and Grok adapters has a balance that this ADR can show.
A person gains only with an OpenRouter or DeepSeek account, which today means the OpenCode adapter. The same number is
on the provider's own billing page.

## Recommendation

**On value alone: do not build it now** (alternative A, also the recommended option of #759). Few people gain, the
number is one click away, and the cost is the engine's first outgoing connection with a key. Token usage (F3.10a)
helps users of every adapter that reports it and needs no new boundary.

**Because the owner keeps it in Phase 3:** build the smallest version, after F3.10a: OpenRouter and DeepSeek, the CLI
first, then a separate decision about the desktop.

## Decision

1. **A closed table of providers in the code.** Each row holds an ID, a display name, the scheme, host and path, the
   kind of key to use, the response parser and the documentation page with the date it was read. v1 has `openrouter`
   and `deepseek`. A new row needs an amendment of this ADR.
2. **Unsupported providers are named with a reason.** `xai`, `anthropic`, `openai` and `gemini` are rows without an
   address. Reading one gives unknown, and nothing is sent.
   - `xai`: `key_too_powerful`. A key that may buy credits and delete API keys is not an acceptable price for one
     number. Open this again when xAI documents a key that can only read billing.
   - `anthropic`, `openai`, `gemini`: `no_balance_api`. Spend is not shown as a balance, and no admin key is asked for.
3. **The narrowest key.** For OpenRouter the help, the documentation and the consent text ask for a Custom management
   key with only Billing: Read Only, and an expiry date. Tarmind cannot check that a key is that narrow and says so.
   For DeepSeek they say that the key can also pay for model calls. Tarmind sends one fixed `GET` whatever the key
   allows.
4. **The key comes from a secret reference and is never stored.** The form is `env/NAME` (F3.8). `local` works when the
   keychain provider exists (F3.8b). A literal key is refused, and the error does not repeat it. The reference is
   resolved after consent, for one read, and is dropped after it; `serve` also resolves it at start for the redaction of
   decision 15. A key is refused before the network when it is
   empty, longer than 512 bytes or not visible ASCII.
5. **ADR-0029 decision 1 gets a second, separate use.** Only the composition root imports the secret provider, as
   today. The balance read is no run: it takes no reference from a graph, and a run never triggers it.
6. **Only an explicit request.** One request makes one HTTP exchange. No read happens at start, during a run, in the
   background, on a timer, when a screen opens, or as part of `GET /capabilities`, `self-check` or `diagnostics`.
   A gate, budget or policy never uses the result.
7. **No address from outside.** No graph field, flag, variable, setting or request body can change scheme, host, port,
   path or method. Tests replace the connection inside the package; there is no switch for it.
8. **The HTTP exchange.** It follows the rules of `internal/agent/model` and is stricter:

   | Rule | Value |
   | --- | --- |
   | Request | `GET`, no body, no query; headers `Authorization: Bearer`, `Accept: application/json`, `User-Agent: tarmind` (no version, system or machine) |
   | TLS | HTTPS only, TLS 1.2 or later, certificate and host name verified, system roots |
   | Proxy | none; proxy variables are ignored, so the key goes to no other host |
   | Redirects | never followed; a 3xx is unknown |
   | Cookies, compression, reuse of the connection | off |
   | Time | 10 s in total, from the lookup to the last byte |
   | Size | headers 16 KiB, body 64 KiB |
   | Retry | none; a 429 is unknown with `rate_limited` |
   | At once | one read per provider; a second one is refused with `balance_busy` |

   The code is a new adapter package, `internal/adapter/providerbalance`. Adapters do not import each other (R2), and it
   needs no local or remote classification, so it does not share the model adapter's code.
9. **Strict reading of the answer.** Only status 200 with the documented fields counts. Amounts are decimals of bounded
   length, never floating point. A currency outside the row's list, a missing field, an empty list or extra data after
   the JSON makes the result unknown with `invalid_response`. Text from the provider is never shown.
   - OpenRouter: `total_credits - total_usage`, in USD. When grant fields are present, the result carries the note
     `grants_not_counted`.
   - DeepSeek: `total_balance` per currency. Currencies are never added or converted.
10. **What is shown.** Provider, amount, currency and the time the answer was complete (UTC in JSON, local time for
    people). People see two decimals, rounded down; JSON has the exact decimal text. A zero or negative balance from
    the provider is shown as such.
11. **Unknown is never 0.** An unknown result has `state: unknown`, a reason and no amount member. The reasons are
    `no_balance_api`, `key_too_powerful`, `key_not_set`, `key_invalid`, `key_refused` (401 or 403), `rate_limited`,
    `http_status`, `transport`, `timeout`, `response_too_large`, `invalid_response` and `canceled`. No reason carries an
    address, a header or provider text.
12. **Nothing is recorded.** The result is an answer to one request. It is no event, and it is not in the run store,
    logs, exports, artifacts, the diagnostics bundle or a file. The desktop keeps the last result in memory until it
    closes. There is no event because nothing is executed: the reason code is the evidence of a failed read.
13. **CLI.** `tarmind balance` lists the rows and sends nothing. `tarmind balance PROVIDER --key env/NAME` prints the
    consent text, does not read the key, sends nothing and exits 2. With `--send-key` it reads. Exit 0 is a known
    balance, 1 is unknown, 2 is a usage error or missing consent. `--json` uses the usual envelope.
14. **API.** `serve --balance-key PROVIDER=env/NAME` names the reference at start, and nothing is sent then.
    `GET /balances` lists the rows, and whether each has a reference, and sends nothing.
    `POST /balances/{provider}/read` takes exactly `{"consent":"send_key"}`; anything else is refused with
    `balance_consent_required` before the key is resolved. A client cannot name a variable, an address or a key. The
    routes keep the token and Host rules of ADR-0019. The exchange ends when the client leaves or the server stops.
15. **The key's variable is kept out of runs.** `serve` adds its value, when set, to the redaction set of every run it
    starts. It refuses a graph that names the variable in `env`, `env_allowlist`, `input_env`, `environment_refs` or as
    a secret, with `balance_key_in_graph`. A person who uses DeepSeek for both needs a second variable for the balance.
    The rule covers the runs of that `serve` process.
16. **Consent before the first call.** The text names: the host, the kind of key, the name of the variable, that
    Tarmind itself sends the key, that the provider sees the key, the network address and the name Tarmind, what else
    such a key may do, and that nothing is stored. Example for OpenRouter:

    > Tarmind will send the key in OPENROUTER_BILLING_KEY to openrouter.ai to read your balance. OpenRouter sees the
    > key, your network address and the name Tarmind. Use a management key with only "Billing: Read Only": Tarmind
    > cannot check what your key allows. The balance and the key are not saved.

    The CLI asks for `--send-key` on every call. The desktop asks before the first read of each provider after the app
    starts, and its button stays the explicit request for each later read. Consent is not saved.
17. **A person without such a provider** sees nothing on the run, inspector and Inbox screens. Settings has one
    collapsed row, "API balance", with "No provider set up" and the list of supported providers. There is no warning or
    reminder. The CLI list shows unsupported providers with their reason.
18. **Local-first stays.** No other function needs this one, and it works without a Tarmind account or server.

### What is promised, and what is not

Promised: one request goes to one fixed host after consent; the key is in no event, log, export, stored file, API
answer or error; an unread balance is never a number.

Not promised: that the provider's number is current or complete; that the key is as narrow as it should be; what the
provider does with a request. The operating system and the lookup of the host name see which host is contacted.

## Alternatives considered

### Alternative A: do not build it

Pros:

- No new boundary, no key for billing, no provider formats to follow.
- The provider's own page shows the number.

Cons:

- Goes against the owner's words on #759, so only the owner can choose it.

### Alternative B: every provider with a documented balance API, xAI included

Pros:

- One more provider, the one behind the Grok adapter.

Cons:

- Asks for a key that can create and delete keys and top up the account, and for a team ID. The harm of a leak is far
  larger than the use of the number.

### Alternative C: show spend from the admin APIs of Anthropic and OpenAI

Pros:

- Covers the most used providers.

Cons:

- Spend is not a balance. Admin keys manage the organization, and individual Anthropic accounts cannot make one.
  Estimating a balance is out of scope of F3.10b.

### Alternative D: use the key that the agent already has

Pros:

- Nothing to set up.

Cons:

- A key given for model calls would be sent for another purpose without a clear act. For OpenRouter it is often the
  wrong kind of key.

### Alternative E: only a link to the provider's billing page

Pros:

- No key and no request by Tarmind; works for every provider.

Cons:

- Does not meet F3.10b-AC1. It is the best replacement if the owner chooses A.

### Alternative F: read in the background and warn when low

Pros:

- A warning before a run fails for lack of credit.

Cons:

- Sends the key without a request. Budgets and limits are F5.11.

### Alternative G: a command of the person's choice that prints the balance

Pros:

- Tarmind never holds the key; any provider works.

Cons:

- A new way to start a program from a setting, and every person writes a script.

## Consequences

### Positive

- The boundary is small and can be tested: two hosts, one method, no input that changes the address.
- A supported provider's balance is readable without its web page, and an unknown one never looks like 0.

### Negative / trade-offs

- The engine opens an outgoing connection with a key for the first time.
- Most users get "unknown" or no row at all.
- Two provider formats can change without notice; a change gives `invalid_response` until the row is updated.
- Behind a network that requires a proxy the result is always unknown.
- A DeepSeek user may need the same key in two variables.
- The real answers are not tested in CI, because no test may call a provider.

## Compatibility and migration

The command, flag and two routes are additive. Graphs, hashes, the event schema, the store, the export schema and the
capability report do not change. A `serve` without `--balance-key` starts and runs as before.

## Spec outline

The spec `docs/features/F3.10b-provider-balance.md` is step 1 of the plan. The criteria are proposed. AC1 and AC2 keep
the registry's text; AC3 to AC7 would be new. All tests use a fake HTTPS server on loopback and made-up keys.

| Criterion | Measurable content | Tests |
| --- | --- | --- |
| F3.10b-AC1 | Each supported row gives the exact amount, currency and injected time of a documented answer. Each reason of decision 11 has a case; none has an amount member, and no text shows 0. A real zero is shown as 0.00 | `TestReadReturnsDocumentedBalance`, `TestUnknownResultHasNoAmount`, `TestZeroBalanceIsKnown`, `TestUnsupportedProviderSendsNothing` |
| F3.10b-AC2 | A canary key, also echoed by the fake server in body, header and status text, is absent from stdout, stderr, API answers, the store directory, exports and the diagnostics bundle | `TestBalanceKeyAppearsNowhere`, `TestLiteralKeyIsRefusedWithoutEcho`, `TestServeRedactsBalanceKeyInRuns`, `TestServeRefusesGraphNamingBalanceKey` |
| F3.10b-AC3 | The fake server counts 0 connections, for: the list, a call without consent, the start of `serve`, a full run, `GET /capabilities`, `self-check` and `diagnostics`. The fake secret provider counts 0 reads for the list and for a CLI call without consent. One request with consent makes exactly 1 connection | `TestBalanceWithoutConsentReadsNoKey`, `TestNoBalanceReadWithoutRequest`, `TestOneRequestMakesOneExchange` |
| F3.10b-AC4 | The request has exactly the method, host, path and headers of its row. Proxy variables change nothing. A 301, 302, 307 and 308 reach no second server. An untrusted or wrong certificate stops the exchange before a header is sent | `TestRequestIsFixedPerProvider`, `TestProxyVariablesAreIgnored`, `TestRedirectIsNotFollowed`, `TestCertificateIsVerified` |
| F3.10b-AC5 | A body of 64 KiB + 1 byte, headers over the limit, a server that never answers (fake clock), a client that leaves and a stopping server each end with their reason and leave no connection. A second read at the same time is `balance_busy` | `TestResponseLimits`, `TestReadTimesOut`, `TestReadEndsWithClientAndServer`, `TestSecondReadIsRefused` |
| F3.10b-AC6 | Exponents, long numbers, unknown currencies, missing fields and trailing data are `invalid_response` or read exactly; no input panics | `TestAmountGrammar`, `FuzzParseBalance` |
| F3.10b-AC7 | Desktop: no read before the click and the consent; the dialog names host, variable and rights of the key; unknown shows its reason; with nothing set up no other screen mentions a balance | vitest `[F3.10b-AC7]` and one e2e step with a fake engine answer |

## Plan

Each step is one pull request. Steps 2 to 5 wait for the acceptance of this ADR and come after F3.10a.

1. The spec, the new criteria in the registry and the new boundary in `docs/security-model.md`.
2. The package `internal/adapter/providerbalance`: table, exchange, parsers and tests. No command uses it yet.
3. `tarmind balance`, the consent text and `docs/cli.md`. **Stop here** and let the owner decide about the rest.
4. `serve --balance-key`, the two routes, redaction and the graph refusal.
5. The desktop row in Settings and the variable name in its agent settings.
6. One reading per provider by a person with their own key, recorded in `docs/validation/` without the amount or the
   key. An agent cannot do this step.

## Open questions for the owner

1. Is option B of #759 D1 what was meant, or is alternative A or E acceptable after reading this?
2. Are OpenRouter and DeepSeek enough, with xAI refused because of its key?
3. Is the desktop part (steps 4 and 5) wanted, or is the CLI enough for Phase 3?

## Validation

The criteria above in CI, and step 6 once per provider. If a provider changes its answer or its keys, the row and the
date in this ADR change together.
