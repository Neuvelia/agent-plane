import type { MessageKey } from './i18n'
import type { CheckView } from './reducer'

// A green secret_in_workspace check is not always a clean one: the verdict is green because only a
// finding is red. A search that was not done, or was done in part, is named for what it is and never
// gets a success mark (ADR-0029, "secrets on Windows", S5).

const WORDS: Record<string, MessageKey> = {
  secret_scan_unobserved: 'check.secretSearch.notDone',
  secret_scan_incomplete: 'check.secretSearch.partial',
}

/** What to say instead of the verdict of a secret search that was not finished; undefined for every other check. */
export function unfinishedSearch(check: Pick<CheckView, 'kind' | 'verdict' | 'reason'>): MessageKey | undefined {
  if (check.kind !== 'secret_in_workspace' || check.verdict === 'red') return undefined
  return Object.hasOwn(WORDS, check.reason) ? WORDS[check.reason] : undefined
}
