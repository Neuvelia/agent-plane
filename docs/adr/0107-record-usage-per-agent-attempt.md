# ADR-0107 - An event records the usage of every Agent attempt; event schema 29

**Status:** accepted (owner, 2027-01-01, #737 D1 = A, with #755 D1)
**Date:** 2026-12-31

The owner accepted it on 2027-01-01 (#737 D1 = A, together with #755 D1): usage is recorded always, for every
attempt, also a rejected one, in an event of its own, with event schema 29. The owner accepted with it that an
older build cannot open such a log. Features: F3.10, F3.10a (#755). Answers F3.7-Q1.
Amends ADR-0075 (where the export reads usage).

## Context

Usage reaches the log only as a recorded `usage` output (ADR-0075): the run has to use `--record-values`,
the Agent node has to declare the output, and only the accepted attempt has it. A rejected, timed out,
cancelled or failed attempt spends tokens too. The provider-neutral type, `agent.UsageMetadata`, holds
`input_tokens`, `output_tokens`, `provider_cost`, `currency` and `model_name`; it has no cached or reasoning
count. Adapters are untrusted sources of numbers.

## Decision

1. **An own event, `usage_recorded`.** One per Agent executor call that reported something believable, with
   the node run id and, in a loop, the attempt id. An Agent node outside a loop has no attempt events: its
   one call is its attempt, identified by the node run.
2. **Always on.** It needs no `--record-values`, no declared output and no flag, and it is written whatever
   the outcome of the call is: accepted, rejected, needs intervention, execution error, timeout or cancelled.
3. **Written when the call returns**, by the worker, before the check of the attempt runs and before the
   batch is accepted. A run that stops afterwards keeps it, and a resumed run appends to the same log, so the
   usage of earlier attempts and node runs stays.
4. **Fields, all optional:** `input_tokens`, `output_tokens`, `provider_cost`, `currency`. No cached or
   reasoning count, because the provider-neutral type has none; adding one is a later schema change. No model
   name. The only text from the agent is the currency code.
5. **Unknown is absent, never 0.** A reported 0 is recorded as 0. Each member is judged on its own:
   - a token count is an integer from 0 to 2^40;
   - a cost is a plain non-negative decimal (`^[0-9]+(\.[0-9]+)?$`) of at most 32 bytes and at most 1e9, as
     the adapter spelled it. A cost with an exponent (`9.5e-05`, the usual spelling of a small one) is written
     as the same value in that form, by moving the point in the text, with no float rounding; the reported
     text and the plain one are each held to the 32 bytes;
   - a currency is `^[A-Za-z]{3,8}$` and is kept only beside a cost;
   - a member whose text contains a value the run redacts is left out.

   A negative, huge or non-numeric value is unknown. A report with no token count and no cost writes no event.
   The event schema refuses anything outside these bounds.
6. **Event schema 29** (`events.SchemaUsageRecorded`). The event type is rejected in a log stamped below 29.
7. **Export.** The export reads `usage_recorded` first: the token counts, the cost and the currency of an
   attempt that has the event come from it alone, so a recorded `usage` output of the same attempt is never
   counted again. `model_name`, which the event never carries, still comes from the recorded output. An
   attempt without the event, as in every older log, is read from the recorded output, now held to the same
   bounds of decision 5 for token counts and cost (an exponent in a recorded output stays unknown, F3.7
   criterion 14). A later
   event for the same attempt replaces the earlier one; nothing is added up. The export format is unchanged
   (`export_schema_version` 1, 12 CSV columns).
8. **The `usage` output port is unchanged.** It stays a graph value that other nodes can read.
9. **No total.** No event, summary or export adds costs across providers or currencies.

## Alternatives considered

### A new optional member on `attempt_finished` (and on `node_finished`)

Pros:

- One event less per call: a typical loop event is about 430 bytes, about 45 of them the payload.

Cons:

- An Agent node outside a loop has no `attempt_finished`, so the member would be needed on two events.
- Both are written when the batch is accepted. A run that stops between the call and the acceptance would
  lose usage that was already spent.
- `attempt_finished` is also written by paths that ran no call (a resume closing an abandoned attempt).

### Comparison of the two

| | Own event | Member on attempt events |
| --- | --- | --- |
| Event size | one bounded event per call that reported | smaller |
| Export | one new case | two new cases |
| Replay | a reader that does not need usage skips one type | every reader of two payloads changes |
| Resume | kept from the moment the call returned | lost if the run stops before acceptance |
| Older readers | refuse schema 29 | refuse schema 29 (unknown payload fields are rejected) |

## Consequences

### Positive

- Every attempt an adapter reports on has its usage, with value recording off.
- F3.7-Q1 is answered without tying usage to recorded content.

### Negative / trade-offs

- An adapter that returns no usage with an error, or that does not return before it is abandoned
  (`executor_abandoned`), leaves that attempt unknown. The same holds for a process that is killed during the
  call.
- A cost whose plain form is longer than 32 bytes, such as `1e-31`, is unknown.
- No registered adapter reports usage yet (#738, #756, #757), so real runs record no event until one does.

## Compatibility and migration

Logs of schemas 1 to 28 read unchanged. A Tarmind that knows only schema 28 refuses a newer log as an
unsupported schema (ADR-0027 decision 3). Graphs, the export format and the run store layout do not change.

## Validation

Tagged tests (F3.10a-AC1): accepted, rejected, failed, timed out, cancelled, tiered, isolated, resumed and
non-loop attempts; partial, missing and hostile values; a redacted currency; schema checks; JSON and CSV
export with and without a recorded output; an older log.
