# ADR-0090 - The desktop app is English only

**Status:** accepted (owner, 2026-12-28)
**Date:** 2026-12-28

## Context

F2.5a shipped the desktop renderer with two message catalogues, English and
Polish, and a language choice in Settings, the profile menu (F2.5c, ADR-0047)
and the header of first-start setup (ADR-0087). Every change to a text had to be
written and reviewed twice. On 2026-12-28 the product owner decided to remove
Polish completely: some translations read oddly and one language is enough.

## Decision

1. The desktop app is written in English only, on every system, whatever the
   system language.
2. There is no language choice anywhere: not in Settings, the profile menu,
   setup, the command palette or Storybook. The profile menu keeps one submenu,
   Appearance.
3. Texts stay in one place: the typed catalogue `desktop/src/i18n/en.ts`, read
   through `t(key, params)`. Plural messages use `one` and `other`.
4. Numbers, dates and plurals are formatted as `en`, the formatting English
   users already had. `<html lang>` is `en`.
5. Electron main's own texts (the Connect confirmation, ADR-0088) are English.
6. A language saved by an older version (`agentplane.locale` in the renderer's
   storage) is not read. It is left in place.
7. Text that belongs to the person (names, paths, graph texts, recorded values)
   is shown as it is, in any alphabet. The bundled fonts keep their Latin
   Extended range.

## Alternatives considered

### Keep Polish and fix the wording

Pros: Polish speakers keep a Polish interface.

Cons: every text is still written and reviewed twice. Rejected by the owner.

### Keep the language machinery with one language

Pros: a second language would be cheaper to add.

Cons: unused parameters, a choice with one item and code paths no test can tell
apart.

## What this replaces

- F2.5a requirements 6e, 7 and 8 and its acceptance criteria that name PL: two
  catalogues, the initial language from the system and the toolbar switch.
- ADR-0047: the Language submenu and decision 3 (the "System" language choice);
  its story matrix is now dark and light only.
- ADR-0087: the English / Polski switch in the setup header.
- F2.5f requirement 2: the language row in Settings, General.
- F2.11 requirements 9 and 13: the switch in the setup header, `pl.ts` and the
  initial language.
- ADR-0088: the confirmation's two languages.
- ADR-0089 decision 5: a new draft is no longer renamed by a `set_name` edit;
  the template file's `name` is the only title.
- Every "PL and EN" wording in feature specs, and in ADR-0046, ADR-0049,
  ADR-0050, ADR-0057 and ADR-0080: read it as English. Story runs and screenshots they
  record as evidence included both languages at the time and are not rewritten.

## Consequences

### Positive

- One text to write and review per message; the story smoke renders half as many
  pages.

### Negative / trade-offs

- People who read the app in Polish now read English.
- Adding a language later needs: a second catalogue with a parity test (same keys
  and parameters); a locale passed to `t`, to the number, date and duration
  formatters and to the field help in `editor/inspector/fieldText.ts`; a saved
  choice and controls for it in Settings, the profile menu and setup; main-process
  texts in `electron/findAgent.cjs`; a title edit for new drafts from templates;
  and the story smoke in each language.

## Compatibility and migration

No change to graphs, events, the engine or the API. A graph file created from a
template in Polish keeps its Polish `name`. Nothing is migrated.

## Validation

`desktop/test/english-only.test.tsx`: one catalogue, no language control in the
profile menu, Settings or setup, and English on a Polish system with the old key
saved.
