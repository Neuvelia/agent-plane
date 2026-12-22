import type { ApiFailure } from './api'
import type { MessageKey } from './i18n'

// F2.14 requirements 7, 8 and 9a: the typed 422 refusals of POST /runs for an Agent graph
// (ADR-0060 decision 4, cmd/agentplane/agentchecks.go and workspacecheck.go). The screen
// branches on `error.code`, never on the English message. A message that carries facts the
// body has nowhere else (variable names, adapter statuses) is shown as received.

/** The reason codes of the four checks, in the order the engine runs them. */
export const AGENT_REFUSAL_CODES = ['agent_environment_not_redacted', 'workspace_not_registered', 'adapter_not_registered', 'adapter_unavailable'] as const

export type AgentRefusalCode = (typeof AGENT_REFUSAL_CODES)[number]

/** What New run shows for a refusal: a title, the step that fixes it, the refused nodes and whether the engine's message adds facts. */
export interface AgentRefusal {
  code: AgentRefusalCode
  title: MessageKey
  remedy: MessageKey
  nodes: string[]
  showMessage: boolean
}

const TEXT: Record<AgentRefusalCode, { title: MessageKey; remedy: MessageKey; showMessage: boolean }> = {
  agent_environment_not_redacted: { title: 'newrun.refusal.notRedacted', remedy: 'newrun.refusal.notRedactedFix', showMessage: true },
  // The message is the fixed remedy and names no path; the nodes and the localized remedy say it all.
  workspace_not_registered: { title: 'newrun.refusal.workspace', remedy: 'newrun.refusal.workspaceFix', showMessage: false },
  adapter_not_registered: { title: 'newrun.refusal.notRegistered', remedy: 'newrun.refusal.notRegisteredFix', showMessage: true },
  adapter_unavailable: { title: 'newrun.refusal.unavailable', remedy: 'newrun.refusal.unavailableFix', showMessage: true },
}

const isAgentCode = (code: string | undefined): code is AgentRefusalCode => (AGENT_REFUSAL_CODES as readonly string[]).includes(code ?? '')

/** The Agent refusal a failed start carries; null for any other failure. */
export function agentRefusal(failure: ApiFailure | null): AgentRefusal | null {
  if (!failure || !isAgentCode(failure.code)) return null
  return { code: failure.code, ...TEXT[failure.code], nodes: failure.nodes ?? [] }
}
