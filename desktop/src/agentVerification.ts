import source from './agentVerification.json'

// F2.14 requirement 12: whether the project has run an adapter against its real CLI, read
// from `agentVerification.json`. `scripts/roadmapcheck` keeps each `met` flag equal to the
// registry, and a Go test keeps the ids equal to the engine's adapter table, so the renderer
// never hard-codes the list. The answer is a static fact about the project, never a claim
// about the person's machine.

/** An entry of version 1 of the file. Codex names the feature that verified it (`verified_by`). */
interface Entry {
  criterion?: unknown
  verified_by?: unknown
  met?: unknown
}

/** The file as read: version 1, adapter id to entry. */
export interface VerificationSource {
  version: number
  adapters: Readonly<Record<string, Entry>>
}

/** Verified names the criterion or feature that recorded the real smoke; unverified names the open criterion when there is one. */
export type Verification = { kind: 'verified'; by: string } | { kind: 'unverified'; criterion: string | null }

const text = (v: unknown): string | null => (typeof v === 'string' && v !== '' ? v : null)

/**
 * The verification of one adapter. Only an entry of a version 1 file whose `met` is
 * `true` reads as verified; an unknown adapter, another file version or any other
 * value reads as not verified, so the badge is never dropped by mistake.
 */
export function verificationOf(id: string, file: VerificationSource = source): Verification {
  const entry = file.version === 1 && Object.prototype.hasOwnProperty.call(file.adapters, id) ? file.adapters[id] : undefined
  const by = text(entry?.verified_by) ?? text(entry?.criterion)
  if (entry?.met === true && by) return { kind: 'verified', by }
  return { kind: 'unverified', criterion: text(entry?.criterion) }
}
