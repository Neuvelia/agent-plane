import { engineMaxConcurrency, type CapabilityResult } from './capabilities'
import type { RunView } from './reducer'

// F2.5e requirement 6, ADR-0064: the per-run max concurrency of New run, and the value a run
// recorded. The engine owns both bounds and the check; the renderer only keeps a chosen value
// inside the bounds the capability report gives, so a click never asks for what the engine
// would refuse. The engine still checks every request (400 / 422 max_concurrency_above_limit).

/** The engine's default and limit (`engine.max_concurrency` of the capability report). */
export interface ConcurrencyBounds {
  default: number
  limit: number
}

/** The stable code of the engine's 422 for a value above `serve --max-concurrency` (internal/api/concurrency.go). */
export const CONCURRENCY_ABOVE_LIMIT = 'max_concurrency_above_limit'

/** The first event schema whose `run_started` carries `max_concurrency` (ADR-0064 decision 4). */
export const FIRST_CONCURRENCY_SCHEMA = 19

/** The bounds from a capability read; null while it is loading, failed or carries no usable value. */
export function concurrencyBounds(capabilities: CapabilityResult | 'loading' | null): ConcurrencyBounds | null {
  return capabilities && capabilities !== 'loading' && capabilities.kind === 'ok' ? engineMaxConcurrency(capabilities.report) : null
}

const isWithin = (value: number | null, bounds: ConcurrencyBounds): value is number => value !== null && Number.isInteger(value) && value >= 1 && value <= bounds.limit

/**
 * A chosen value that still holds under `bounds`: an integer from 1 to the limit. Anything else
 * (no bounds, a fraction, out of range) is dropped and the engine default applies (`null`).
 */
export function keptConcurrency(chosen: number | null, bounds: ConcurrencyBounds | null): number | null {
  return bounds && isWithin(chosen, bounds) ? chosen : null
}

/** The value the stepper shows: the chosen one, else the engine default; null when unknown. */
export function shownConcurrency(chosen: number | null, bounds: ConcurrencyBounds | null): number | null {
  return bounds ? (keptConcurrency(chosen, bounds) ?? bounds.default) : null
}

/** One step down (-1) or up (+1) from the shown value, kept from 1 to the limit; null when unknown. */
export function steppedConcurrency(chosen: number | null, bounds: ConcurrencyBounds | null, delta: 1 | -1): number | null {
  const shown = shownConcurrency(chosen, bounds)
  if (shown === null || !bounds) return null
  return Math.min(bounds.limit, Math.max(1, shown + delta))
}

/**
 * What `POST /runs` carries as `max_concurrency`: the chosen value when it differs from the engine
 * default, otherwise nothing, so the default applies (ADR-0064 decision 2: absent is the default).
 */
export function requestedConcurrency(chosen: number | null, bounds: ConcurrencyBounds | null): number | undefined {
  const kept = keptConcurrency(chosen, bounds)
  return kept === null || kept === bounds?.default ? undefined : kept
}

/** What a run recorded: its value, not recorded (a log below schema 19) or unknown (no run_started yet, or a bad value). */
export type RecordedConcurrency = { kind: 'value'; value: number } | { kind: 'notRecorded' } | { kind: 'unknown' }

/** The max concurrency a run used, from its reduced `run_started` (ADR-0064 decision 4). */
export function recordedConcurrency(run: RunView): RecordedConcurrency {
  const schema = run.startedSchema
  if (schema === undefined) return { kind: 'unknown' }
  if (schema < FIRST_CONCURRENCY_SCHEMA) return { kind: 'notRecorded' }
  const value = run.maxConcurrency
  return value !== undefined && Number.isInteger(value) && value >= 1 ? { kind: 'value', value } : { kind: 'unknown' }
}
