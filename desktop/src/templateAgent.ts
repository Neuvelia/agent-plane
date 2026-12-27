import type { CapabilityReport } from './capabilities'
import type { MessageKey } from './i18n'
import { agentsRunOn } from './settings/agentConfig'
import { agentStates } from './setupAgents'
import type { AgentRow, AgentSettings } from './types'

// F2.12 requirement 11 (ADR-0089): the bundled agent templates name no agent.
// These are the agents "New graph" and setup may fill in, and the environment
// names each signs in with. Only names are read here: main never sends a value
// (ADR-0062), so none can reach a draft.

/** A connected agent and the at most one name its draft lists in `environment_refs`; empty: the person still has something to do. */
export interface TemplateAgent {
  id: string
  envNames: string[]
  /** Several keys are set and only the person can say which one the graph uses, so none is filled in. */
  severalKeys?: true
}

// ADR-0062 decision 2: Codex has no provider name; it signs in from its own
// folder, and only when the person listed the name for Codex in Settings. With
// both listed CODEX_HOME wins (ADR-0089): it names that folder and nothing else.
const CODEX_HOMES = ['CODEX_HOME', 'HOME']
// The OpenCode adapter owns these names and refuses a node that lists them (ADR-0057).
const openCodeReserved = (name: string) => name === 'HOME' || name.startsWith('XDG_') || name.startsWith('OPENCODE_')

const setNames = (row: AgentRow) => new Set(row.env.filter((e) => e.set).map((e) => e.name))

/** The names the person listed for OpenCode that are set and that its adapter accepts. */
function openCodeKeys(row: AgentRow): string[] {
  const set = setNames(row)
  return row.extraNames.filter((n) => set.has(n) && !openCodeReserved(n))
}

/**
 * At most one name: the provider's first that is set (Claude Code refuses both
 * of its names, ADR-0081); for Codex its folder, when the person listed it; for
 * OpenCode the listed key, only when exactly one is set, because each key is
 * another provider's account and the app does not pick one (ADR-0089).
 */
export function signInNames(row: AgentRow): string[] {
  const set = setNames(row)
  if (row.providerNames?.length) return row.providerNames.filter((n) => set.has(n)).slice(0, 1)
  if (row.id === 'codex') return CODEX_HOMES.filter((n) => set.has(n) && row.extraNames.includes(n)).slice(0, 1)
  const keys = openCodeKeys(row)
  return keys.length === 1 ? keys : []
}

function templateAgent(row: AgentRow): TemplateAgent {
  const several = row.id === 'opencode' && openCodeKeys(row).length > 1
  return { id: row.id, envNames: signInNames(row), ...(several ? { severalKeys: true } : {}) }
}

/** The connected agents, in the order setup's second step lists them. None without a report, settings or a system agents run on. */
export function templateAgents(report: CapabilityReport | null, settings: AgentSettings | null): TemplateAgent[] {
  if (!report || !settings || !agentsRunOn(report.engine.os)) return []
  return agentStates(report, settings).flatMap((s) => {
    const row = settings.adapters.find((a) => a.id === s.id)
    return s.kind === 'connected' && row ? [templateAgent(row)] : []
  })
}

/** The first connected agent with everything it needs, or null: the one setup fills in. */
export function readyAgent(agents: readonly TemplateAgent[]): TemplateAgent | null {
  return agents.find((a) => a.envNames.length > 0) ?? null
}

/** The one notice about what a chosen agent still needs from the person, or null. */
export function missingSignIn(agent: TemplateAgent): MessageKey | null {
  if (agent.envNames.length > 0) return null
  if (agent.severalKeys) return 'picker.agent.several.opencode'
  if (agent.id === 'codex') return 'picker.agent.missing.codex'
  return agent.id === 'opencode' ? 'picker.agent.missing.opencode' : 'picker.agent.missing.key'
}
