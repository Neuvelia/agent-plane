import type { CapabilityReport, CapabilityTool } from '../capabilities'

// The design's order of the agent rows of the capability report (F2.5f).
const ORDER = ['codex', 'claude', 'cursor-agent', 'gemini', 'grok', 'copilot', 'opencode']

/** Agent rows only (adapters and CLIs), known agents in the design's order, unknown ones after them as received. */
export function agentRows(report: CapabilityReport): CapabilityTool[] {
  const agents = report.tools.filter((t) => t.kind === 'agent_adapter' || t.kind === 'agent_cli')
  const rank = (t: CapabilityTool) => (ORDER.includes(t.id) ? ORDER.indexOf(t.id) : ORDER.length)
  return agents.map((t, i) => ({ t, i })).sort((a, b) => rank(a.t) - rank(b.t) || a.i - b.i).map(({ t }) => t)
}
