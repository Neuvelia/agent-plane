# ADR-0104 - Editor start screen with template cards, and a template with two agents

**Status:** proposed
**Date:** 2026-12-31
**Features:** F2.12 (graph templates), F2.1b (graph editor v2)
**Amends:** F2.12 requirement 6 (rule S7: at most one agent node)
**Related:** ADR-0015 (scheduling of agents), ADR-0024 (worktree isolation), ADR-0050, ADR-0089, ADR-0090, ADR-0102 (graph chat)

## Context

With no graph open the editor showed one small card with "Open" and "New graph". The templates were behind a dialog
with a list of names, so a person could not see what a graph looks like before creating it. The owner asked for a
screen of template cards with a drawing of each graph, more templates and a blank graph, and for a prompt field for
an agent under them.

Rule S7 allows one agent node per template, so no template could show two agents working at once.

## Decision

1. The editor with no graph open shows the templates as cards: six first, the rest behind "Show all templates", then
   the blank graph, with "Open" above and the recent graphs below. The New graph dialog stays for the graph menu.
2. A card is one press. A template with an agent or a repository to choose asks for them in a small dialog (the same
   choices and edits as ADR-0089); every other card goes straight to the save dialog.
3. The drawing on a card uses the positions, connections and step kinds of the template file. They are constants in
   the renderer, compared with every file by a test, so the renderer still parses no YAML.
4. Three templates are added: `write-tests`, `update-docs` and `two-reviews`.
5. Rule S7 allows at most two agent nodes. In a template with two, both wait for one human approval that says two
   agents start, neither depends on the other, and each has `isolation: worktree` and is listed in `units`. Without it the scheduler runs agents
   of one checkout one after another (ADR-0015), and "at once" would be untrue.
6. The prompt field is not part of this change. It needs an engine that turns a message into a graph draft, which is
   F3.13 (ADR-0102, proposed). A field that does nothing is not shipped.

## Alternatives considered

- **Two reviewers in one checkout.** They would accept uncommitted changes, but run one after another. Rejected: the
  template exists to show parallel agents. `code-review` still reads the checkout as it is.
- **Templates for schedules, mail or prices**, as in the owner's example screen. The engine has no triggers, and the
  safety rules allow no network. Rejected.
- **Parse the YAML in the renderer for the drawing.** Rejected: the engine owns the format (F2.12 requirement 9).

## Consequences

- A person sees the shape of a graph before creating it, and creates one with fewer steps.
- `two-reviews` starts two agent runs after one approval, so it can cost twice as much. Its prompt says so.
- `two-reviews` reads the last commit, and the engine refuses to start it in a repository with uncommitted changes
  (ADR-0024). The card and the file say so.
- A new template needs its shape in `templatePreview.ts`; the test fails without it.

## Compatibility and migration

No change to the graph schema, events, API, edit operations or existing templates. Created graphs are unaffected.

## Validation

F2.12-AC7 and F2.12-AC8: `desktop/test/start-screen.test.tsx`, the stories `Start*`, the "F2.12 templates" step of
`desktop/e2e/demo.cjs` and `TestTwoAgentTemplatesCanRunTheirAgentsAtTheSameTime`; with a stand-in agent, `TestTwoReviewsTemplateRunsBothAgentsAtTheSameTime`.
