import { plainDiagnostic } from './diagnosticText'
import type { MessageKey } from './i18n'
import type { CheckView, NodeView } from './reducer'

// Why a failed node failed: the reason of its red check, else its first
// diagnostic code, else its failure kind. A green check never explains a
// failure. Everything here reads recorded facts only.

export const redCheck = (check: CheckView | undefined): CheckView | undefined => (check?.verdict === 'red' ? check : undefined)

/** The red check that ended the node's run: of its last attempt, else of the node itself. */
export function endingRedCheck(n: NodeView): CheckView | undefined {
  const last = n.attempts.filter((a) => a.nodeRunId === n.nodeRunId).pop()
  return redCheck(last?.check) ?? redCheck(n.check)
}

export const codeText = (code: string | undefined): MessageKey | undefined => (code === undefined ? undefined : plainDiagnostic(code))

/** The sentence for a failed node that no red check explains. */
export function failureSentence(n: NodeView): MessageKey | undefined {
  return n.status === 'failed' && !endingRedCheck(n) ? codeText(n.diagnosticCodes[0]) : undefined
}
