import type { MessageKey } from './i18n'

// Plain words for the engine's codes that a person may not understand (F3.8, F3.9f).
// The code and the engine's own message stay beside them.

const PLAIN: Record<string, MessageKey> = {
  agent_output_holds_secret: 'failure.agentOutputHoldsSecret',
  E_CONFINEMENT_UNAVAILABLE: 'diagnostic.E_CONFINEMENT_UNAVAILABLE',
  E_CONFINEMENT_FAILED: 'diagnostic.E_CONFINEMENT_FAILED',
  W_CONFINEMENT_LOCALHOST: 'diagnostic.W_CONFINEMENT_LOCALHOST',
}

/** The sentence for a diagnostic code, when there is one. */
export const plainDiagnostic = (code: string): MessageKey | undefined => (Object.hasOwn(PLAIN, code) ? PLAIN[code] : undefined)
