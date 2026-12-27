import type { CapabilityReport } from './capabilities'
import type { MessageKey } from './i18n'
import { agentsRunOn } from './settings/agentConfig'
import { agentStates } from './setupAgents'
import type { AgentRow, AgentSettings } from './types'

// F2.12 requirement 11 (ADR-0089): the bundled agent templates name no agent.
// These are the agents "New graph" and setup may fill in, and the environment
// names each signs in with. Only names are read here: main never sends a value
// (ADR-0062), so none can reach a draft.

/** A connected agent and the names its draft lists in `environment_refs`; empty: what it needs is not set up. */
export interface TemplateAgent {
  id: string
  envNames: string[]
}

// ADR-0062 decision 2: Codex has no provider name; it signs in from its own
// folder, and only when the person listed the name for Codex in Settings. With
// both listed CODEX_HOME wins (ADR-0089): it names that folder and nothing else.
const CODEX_HOMES = ['CODEX_HOME', 'HOME']
// The OpenCode adapter owns these names and refuses a node that lists them (ADR-0057).
const openCodeReserved = (name: string) => name === 'HOME' || name.startsWith('XDG_') || name.startsWith('OPENCODE_')

/**
 * The provider's first name that is set, so exactly one (Claude Code refuses
 * both of its names, ADR-0081); for an agent without provider names, what the
 * person listed for it and is set: one folder name for Codex, the key names for OpenCode.
 */
export function signInNames(row: AgentRow): string[] {
  const set = new Set(row.env.filter((e) => e.set).map((e) => e.name))
  if (row.providerNames?.length) return row.providerNames.filter((n) => set.has(n)).slice(0, 1)
  const own = row.extraNames.filter((n) => set.has(n))
  if (row.id === 'codex') return CODEX_HOMES.filter((n) => own.includes(n)).slice(0, 1)
  return own.filter((n) => !openCodeReserved(n))
}

/** The connected agents, in the order setup's second step lists them. None without a report, settings or a system agents run on. */
export function templateAgents(report: CapabilityReport | null, settings: AgentSettings | null): TemplateAgent[] {
  if (!report || !settings || !agentsRunOn(report.engine.os)) return []
  return agentStates(report, settings).flatMap((s) => {
    const row = settings.adapters.find((a) => a.id === s.id)
    return s.kind === 'connected' && row ? [{ id: s.id, envNames: signInNames(row) }] : []
  })
}

/** The first connected agent with everything it needs, or null: the one setup fills in. */
export function readyAgent(agents: readonly TemplateAgent[]): TemplateAgent | null {
  return agents.find((a) => a.envNames.length > 0) ?? null
}

/** The one sentence about what a chosen agent still needs, or null. */
export function missingSignIn(agent: TemplateAgent): MessageKey | null {
  if (agent.envNames.length > 0) return null
  if (agent.id === 'codex') return 'picker.agent.missing.codex'
  return agent.id === 'opencode' ? 'picker.agent.missing.opencode' : 'picker.agent.missing.key'
}
