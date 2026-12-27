import type { CapabilityReport, CapabilityTool } from './capabilities'
import type { MessageKey } from './i18n'
import { agentsRunOn, canConnect, missingKeys, settingsTool } from './settings/agentConfig'
import { agentRows } from './settings/agentOrder'
import type { AgentRow, AgentSettings } from './types'

// Pure model of setup step 2, "Connect your AI agent" (F2.11 requirement 10,
// ADR-0087): one row per agent of the report, each with one state and at most
// one action. The engine decides whether an agent runs; this only words it.

export interface AgentGuide {
  /**
   * The vendor's install command, or null when none is confirmed. Never run by the app. A command is listed only
   * when the program it installs passed the adapter's `Detect`: the npm packages of Codex, Gemini CLI and Copilot
   * install a Node.js script, which the adapters cannot start (ADR-0054, ADR-0056).
   */
  install: string | null
  /** How to sign in through Tarmind, as the adapter's ADR allows it. */
  signIn: MessageKey
}

/** Install commands as read in the vendors' documentation, and tried against the adapter, on this date. */
export const INSTALL_COMMANDS_READ = '2026-12-27'

export const AGENT_GUIDES: Readonly<Record<string, AgentGuide>> = {
  codex: { install: null, signIn: 'setup.signIn.codex' },
  claude: { install: 'npm install -g @anthropic-ai/claude-code@latest', signIn: 'setup.signIn.claude' },
  'cursor-agent': { install: null, signIn: 'setup.signIn.cursor-agent' },
  gemini: { install: null, signIn: 'setup.signIn.gemini' },
  grok: { install: null, signIn: 'setup.signIn.grok' },
  copilot: { install: null, signIn: 'setup.signIn.copilot' },
  opencode: { install: null, signIn: 'setup.signIn.opencode' },
}

/** What the person can do on a row. `update` and `install` open the same panel under another name. */
export type AgentAction = 'connect' | 'reconnect' | 'install' | 'update' | 'key' | 'model' | 'check'

export type AgentState = { id: string; version: string } & (
  | { kind: 'connected'; action: null }
  | { kind: 'installed'; action: 'connect' | null }
  | { kind: 'missing'; action: 'install' }
  | { kind: 'no_key'; action: 'key'; name: string }
  | { kind: 'problem'; problem: MessageKey; action: AgentAction }
)

/** Why a connected agent still cannot run, or null. */
function setupGap(tool: CapabilityTool, config: AgentRow | undefined): AgentState | null {
  const base = { id: tool.id, version: tool.version }
  if (!config) return null
  if (config.invalid) return { ...base, kind: 'problem', problem: 'setup.problem.invalid', action: 'reconnect' }
  if (config.option && !config.model) return { ...base, kind: 'problem', problem: 'setup.problem.model', action: 'model' }
  // The same rule as Settings, Agents; the first name of the first missing key is the one to add.
  const name = missingKeys(config)[0]?.[0]
  return name ? { ...base, kind: 'no_key', action: 'key', name } : null
}

/** `os` is the engine's system: Connect is offered by the same rule as in Settings (`canConnect`). */
export function agentState(reported: CapabilityTool, config: AgentRow | undefined, os: string): AgentState {
  const tool = settingsTool(reported)
  const base = { id: tool.id, version: tool.version }
  const problem = (key: MessageKey, action: AgentAction): AgentState => ({ ...base, kind: 'problem', problem: key, action })
  switch (tool.status) {
    case 'available':
      return setupGap(tool, config) ?? { ...base, kind: 'connected', action: null }
    case 'not_configured':
      if (tool.reason !== 'found_on_path') return { ...base, kind: 'missing', action: 'install' }
      return { ...base, kind: 'installed', action: canConnect({ id: tool.id, tool, config }, os) ? 'connect' : null }
    case 'missing':
      // An adapter row is a program the person chose earlier and that is gone now.
      return problem('setup.problem.gone', 'reconnect')
    case 'unsupported_version':
      return problem('setup.problem.old', 'update')
    default:
      return problem(tool.reason === 'probe_failed' ? 'setup.problem.standalone' : 'setup.problem.error', 'check')
  }
}

const RANK: Record<AgentState['kind'], number> = { connected: 0, installed: 1, no_key: 2, problem: 2, missing: 3 }

/** One row per agent of the report: connected, installed, needs attention, not installed. */
export function agentStates(report: CapabilityReport, settings: AgentSettings | null): AgentState[] {
  return agentRows(report)
    .map((tool) => agentState(tool, settings?.adapters.find((a) => a.id === tool.id), report.engine.os))
    .map((s, i) => ({ s, i }))
    .sort((a, b) => RANK[a.s.kind] - RANK[b.s.kind] || a.i - b.i)
    .map(({ s }) => s)
}

/** Shown without folding when no agent is on this computer at all: the two that have a bundled graph. */
const FIRST_CHOICES = ['codex', 'claude']

/** The rows shown outright and those folded under "Other agents" (only when more than three are not installed). */
export function foldAgents(states: readonly AgentState[]): { shown: AgentState[]; folded: AgentState[] } {
  const missing: AgentState[] = states.filter((s) => s.kind === 'missing')
  if (missing.length <= 3) return { shown: [...states], folded: [] }
  const rest = states.filter((s) => s.kind !== 'missing')
  const folded = rest.length > 0 ? missing : missing.filter((s) => !FIRST_CHOICES.includes(s.id))
  return { shown: states.filter((s) => !folded.includes(s)), folded }
}

/**
 * The agents whose bundled graph setup may offer: connected, with the key that graph names. Claude Code's
 * template names ANTHROPIC_API_KEY only, so a subscription token alone would stop its first run.
 */
export function agentsForGraphs(states: readonly AgentState[], settings: AgentSettings | null): Set<string> {
  const ready = (id: string, key: string) =>
    states.some((s) => s.id === id && s.kind === 'connected') && !!settings?.adapters.find((a) => a.id === id)?.env.some((e) => e.name === key && e.set)
  return new Set(ready('claude', 'ANTHROPIC_API_KEY') ? ['claude'] : [])
}

/** The one sentence about a part other than an agent that is wrong on this computer. */
export function partProblems(report: CapabilityReport): MessageKey[] {
  if (!agentsRunOn(report.engine.os)) return []
  const out: MessageKey[] = []
  const tool = (id: string) => report.tools.find((t) => t.id === id && t.kind === 'tool')
  const git = tool('git')
  if (git && git.status !== 'available') out.push(git.reason === 'developer_tools_missing' ? 'setup.part.devtools' : git.status === 'missing' ? 'setup.part.git' : 'setup.part.gitBroken')
  const shell = tool('shell')
  if (shell && shell.status !== 'available') out.push('setup.part.shell')
  return out
}
