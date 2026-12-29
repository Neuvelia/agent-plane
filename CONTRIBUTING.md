# Contributing

## Issues are welcome

Report bugs and ideas as [GitHub issues](https://github.com/Neuvelia/agent-plane/issues). For a
vulnerability follow [SECURITY.md](SECURITY.md) instead.

## Outside pull requests are not merged yet

Tarmind is source-available under [PolyForm Noncommercial 1.0.0](LICENSE) and is also licensed
commercially. Outside contributions need a Contributor License Agreement first, and there is none yet.
Until then, pull requests from outside are not merged.

The rest of this page describes how the maintainers and their coding agents work.

## Principle

Every non-trivial code change should start from a written, testable contract.

For roadmap work, that contract is a file under `docs/features/`.

## Feature workflow

1. Pick exactly one active feature.
2. Read `AGENTS.md` and the feature spec.
3. Create a branch/worktree.
4. Ask Codex for a plan using `prompts/plan.md`.
5. Review the plan before implementation.
6. Implement only the approved scope.
7. Run `make check`.
8. Review the diff using a separate session and `prompts/review.md`.
9. Open a PR using the repository template.

## Branch names

Use the feature identifier where possible:

```text
codex/F0.1-graph-schema
codex/F0.2-graph-validator
fix/event-sequence-regression
```

## Commit messages

Prefer conventional, narrow messages:

```text
feat(graph): add schema v0 types
test(graph): reject missing node references
fix(runtime): preserve accepted sibling output on failure
docs(adr): record event store decision
```

## Pull requests

A PR should contain:

- one coherent feature or fix;
- the relevant tests;
- updated docs if a contract changed;
- an ADR for durable architecture decisions;
- actual check results;
- explicit known limitations.

Avoid unrelated cleanup in feature PRs.

## Start here

1. Read `AGENTS.md`.
2. Read `docs/architecture.md` and `docs/graph-spec.md`.
3. Read `docs/roadmap.md` and the active feature spec under `docs/features/`.

`docs/development-workflow.md` has the full process, including task journals and CI.

## Repository layout

```text
AGENTS.md                  Durable instructions for coding agents
cmd/tarmind/               CLI entrypoint
internal/                  Runtime implementation packages
.agents/graphs/            Example Tarmind graph definitions
docs/architecture.md       Product/runtime architecture contract
docs/domain-model.md       Core entities and invariants
docs/graph-spec.md         Graph Definition Schema v0 draft
docs/features/             Feature specifications and acceptance criteria
docs/adr/                  Architectural decision records
docs/roadmap/              Feature registry and status
desktop/                   Electron shell and React renderer
prompts/                    Codex workflow prompts
experiments/                Measurement data for development/thesis analysis
scripts/                    Local developer commands
```

## Local commands

```bash
make fmt
make test
make check
./scripts/new-feature.sh F0.3 data-bindings
./scripts/new-adr.sh event-store-choice
```

After a change of dependencies, regenerate `THIRD_PARTY_NOTICES` (needs `npm ci` in `desktop/`):

```bash
cd desktop && npm run notices
```
