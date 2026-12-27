import type { CapabilityReport, CapabilityTool } from './capabilities'
import type { MessageKey } from './i18n'
import { agentRows } from './settings/agentOrder'
import type { AgentRow, AgentSettings } from './types'

// Pure model of setup step 2, "Connect your AI agent" (F2.11 requirement 10,
// ADR-0087): one row per agent of the report, each with one state and at most
// one action. The engine decides whether an agent runs; this only words it.

export interface AgentGuide {
  /** The vendor's install command, or null when none is confirmed. Never run by the app. */
  install: string | null
  /** The environment names the adapter accepts as its key (ADR-0062 decision 2); any one is enough. */
  keys: readonly string[]
  /** How to sign in through Tarmind, as the adapter's ADR allows it. */
  signIn: MessageKey
}

/** Install commands as read in the vendors' documentation on this date. */
export const INSTALL_COMMANDS_READ = '2026-12-27'

export const AGENT_GUIDES: Readonly<Record<string, AgentGuide>> = {
  codex: { install: 'npm install -g @openai/codex', keys: [], signIn: 'setup.signIn.codex' },
  claude: { install: 'npm install -g @anthropic-ai/claude-code@latest', keys: ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'], signIn: 'setup.signIn.claude' },
  'cursor-agent': { install: null, keys: ['CURSOR_API_KEY'], signIn: 'setup.signIn.cursor-agent' },
  gemini: { install: 'npm install -g @google/gemini-cli', keys: ['GEMINI_API_KEY'], signIn: 'setup.signIn.gemini' },
  grok: { install: 'curl -fsSL https://x.ai/cli/unified/install.sh | bash', keys: ['XAI_API_KEY'], signIn: 'setup.signIn.grok' },
  copilot: { install: 'npm install -g @github/copilot', keys: ['COPILOT_GITHUB_TOKEN', 'GH_TOKEN'], signIn: 'setup.signIn.copilot' },
  opencode: { install: 'npm install -g @opencode/cli', keys: [], signIn: 'setup.signIn.opencode' },
}

/** What the person can do on a row. `update` and `install` open the same panel under another name. */
export type AgentAction = 'connect' | 'reconnect' | 'install' | 'update' | 'key' | 'model' | 'check'

export type AgentState = { id: string; version: string } & (
  | { kind: 'connected'; action: null }
  | { kind: 'installed'; action: 'connect' }
  | { kind: 'missing'; action: 'install' }
  | { kind: 'no_key'; action: 'key' }
  | { kind: 'problem'; problem: MessageKey; action: AgentAction }
)

/** Why a connected agent still cannot run, or null. */
function setupGap(tool: CapabilityTool, config: AgentRow | undefined): AgentState | null {
  const base = { id: tool.id, version: tool.version }
  if (!config) return null
  if (config.invalid) return { ...base, kind: 'problem', problem: 'setup.problem.invalid', action: 'reconnect' }
  if (config.option && !config.model) return { ...base, kind: 'problem', problem: 'setup.problem.model', action: 'model' }
  const keys = AGENT_GUIDES[tool.id]?.keys ?? []
  if (keys.length > 0 && !config.env.some((e) => e.set && keys.includes(e.name))) return { ...base, kind: 'no_key', action: 'key' }
  return null
}

export function agentState(tool: CapabilityTool, config: AgentRow | undefined): AgentState {
  const base = { id: tool.id, version: tool.version }
  const problem = (key: MessageKey, action: AgentAction): AgentState => ({ ...base, kind: 'problem', problem: key, action })
  switch (tool.status) {
    case 'available':
      return setupGap(tool, config) ?? { ...base, kind: 'connected', action: null }
    case 'detected_no_adapter':
      return { ...base, kind: 'installed', action: 'connect' }
    case 'not_configured':
      return tool.reason === 'found_on_path' ? { ...base, kind: 'installed', action: 'connect' } : { ...base, kind: 'missing', action: 'install' }
    case 'missing':
      // An adapter row is a program the person chose earlier and that is gone now.
      return tool.kind === 'agent_adapter' ? problem('setup.problem.gone', 'reconnect') : { ...base, kind: 'missing', action: 'install' }
    case 'unsupported_version':
      return problem('setup.problem.old', 'update')
    default:
      return problem('setup.problem.error', 'check')
  }
}

const RANK: Record<AgentState['kind'], number> = { connected: 0, installed: 1, no_key: 2, problem: 2, missing: 3 }

/** One row per agent of the report: connected, installed, needs attention, not installed. */
export function agentStates(report: CapabilityReport, settings: AgentSettings | null): AgentState[] {
  return agentRows(report)
    .map((tool) => agentState(tool, settings?.adapters.find((a) => a.id === tool.id)))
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

/** Agents run on Linux and macOS only; elsewhere the step says so instead of listing failures. */
export const agentsRunOn = (os: string) => os === 'linux' || os === 'darwin'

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
