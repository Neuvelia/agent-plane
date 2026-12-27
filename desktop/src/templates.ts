import agentScopedApproval from '../../.agents/templates/agent-scoped-approval.yaml?raw'
import codeReview from '../../.agents/templates/code-review.yaml?raw'
import dependencyUpdate from '../../.agents/templates/dependency-update.yaml?raw'
import fixIssue from '../../.agents/templates/fix-issue.yaml?raw'
import fixIssueClaude from '../../.agents/templates/fix-issue-claude.yaml?raw'
import humanApproval from '../../.agents/templates/human-approval.yaml?raw'
import humanApprovalWindows from '../../.agents/templates/human-approval-windows.yaml?raw'
import index from '../../.agents/templates/index.json'
import modifyTestApprove from '../../.agents/templates/modify-test-approve.yaml?raw'
import parallelShell from '../../.agents/templates/parallel-shell.yaml?raw'
import parallelWindows from '../../.agents/templates/parallel-windows.yaml?raw'
import repoAudit from '../../.agents/templates/repo-audit.yaml?raw'
import shellCheckLoop from '../../.agents/templates/shell-check-loop.yaml?raw'
import { statusOf, type CapabilityReport, type CapabilityTool } from './capabilities'
import { graphIdFromLabel } from './editor/doc'

// F2.12: the bundled pattern templates. They are ordinary graph files from
// .agents/templates, imported as text at build time; nothing is fetched or read
// at runtime. The renderer copies a template and replaces its single `id:` line;
// it never parses or validates the YAML (the engine does, as for any draft).

export interface TemplateEntry {
  id: string
  text: string
  requires: string[]
  platforms: string[]
  /** Number of values the person must fill (the index's placeholders). */
  placeholders: number
  /** Distinct node types, shown in the picker. */
  nodeTypes: string[]
  /** Every node's type in file order, drawn as the setup card's path. */
  flow: string[]
}

const TEXT: Record<string, string> = {
  'parallel-shell': parallelShell,
  'shell-check-loop': shellCheckLoop,
  'human-approval': humanApproval,
  'modify-test-approve': modifyTestApprove,
  'agent-scoped-approval': agentScopedApproval,
  'fix-issue': fixIssue,
  'code-review': codeReview,
  'dependency-update': dependencyUpdate,
  'repo-audit': repoAudit,
  'fix-issue-claude': fixIssueClaude,
  'parallel-windows': parallelWindows,
  'human-approval-windows': humanApprovalWindows,
}
// Node types in file order (test/templates.test.tsx checks them against the files).
const FLOW: Record<string, string[]> = {
  'parallel-shell': ['shell', 'shell', 'shell'],
  'shell-check-loop': ['shell'],
  'human-approval': ['shell', 'human', 'shell'],
  'modify-test-approve': ['shell', 'shell', 'human', 'shell'],
  'agent-scoped-approval': ['human', 'agent', 'human', 'shell'],
  'fix-issue': ['human', 'agent', 'human', 'shell'],
  'code-review': ['human', 'agent', 'human', 'shell'],
  'dependency-update': ['human', 'agent', 'human', 'shell'],
  'repo-audit': ['human', 'agent', 'human', 'shell'],
  'fix-issue-claude': ['human', 'agent', 'human', 'shell'],
  'parallel-windows': ['shell', 'shell', 'shell'],
  'human-approval-windows': ['shell', 'human', 'shell'],
}

/** Picker order (F2.12 requirement 7); `parallel-shell` is the suggested first graph. */
export const TEMPLATE_ORDER = ['parallel-shell', 'shell-check-loop', 'human-approval', 'modify-test-approve', 'agent-scoped-approval', 'fix-issue', 'code-review', 'dependency-update', 'repo-audit', 'fix-issue-claude', 'parallel-windows', 'human-approval-windows'] as const
export type TemplateId = (typeof TEMPLATE_ORDER)[number]
export const SUGGESTED: TemplateId = 'parallel-shell'

type IndexEntry = { id: string; requires: string[]; platforms: string[]; placeholders: unknown[] }
export const TEMPLATES: TemplateEntry[] = TEMPLATE_ORDER.flatMap((id) => {
  const e = (index.templates as IndexEntry[]).find((t) => t.id === id)
  const text = TEXT[id]
  return e && text !== undefined ? [{ id, text, requires: [...e.requires], platforms: [...e.platforms], placeholders: e.placeholders.length, nodeTypes: [...new Set(FLOW[id] ?? [])], flow: [...(FLOW[id] ?? [])] }] : []
})

/**
 * The draft for a template: its text with exactly the one `id: <template id>`
 * line replaced. Null when the text does not have exactly one such line, so the
 * entry is shown as unavailable instead of producing a wrong graph.
 */
export function templateDraft(t: Pick<TemplateEntry, 'id' | 'text'>, label: string): string | null {
  const line = `id: ${t.id}`
  const lines = t.text.split('\n')
  const at = lines.flatMap((l, i) => (l === line || l === `${line}\r` ? [i] : []))
  if (at.length !== 1) return null
  const i = at[0]!
  lines[i] = `id: ${graphIdFromLabel(label)}${lines[i]!.endsWith('\r') ? '\r' : ''}`
  return lines.join('\n')
}

/** The templates for this system first, and the one to suggest among them. An unknown system keeps the listed order. */
export function templatesFor(os: string | undefined): { list: TemplateEntry[]; suggested: string } {
  const here = (t: TemplateEntry) => os === undefined || t.platforms.includes(os)
  return { list: [...TEMPLATES.filter(here), ...TEMPLATES.filter((t) => !here(t))], suggested: os === 'windows' ? 'parallel-windows' : SUGGESTED }
}

// Agent adapters the bundled templates require. A template requiring one gets
// the agentSetup notice: since F2.14 its agent nodes run from the desktop once the
// agent's program is chosen in Settings, Agents, or through `agentplane run`.
const AGENT_SETUP_IDS = new Set(['codex', 'claude'])

export type Notice = { kind: 'platform'; windows: boolean } | { kind: 'requires'; id: string; tool: CapabilityTool | undefined; checked: boolean } | { kind: 'agentSetup' }

/** Notices for a template from the capability report (null when none is available). They inform; nothing is disabled. */
export function noticesFor(t: TemplateEntry, report: CapabilityReport | null): Notice[] {
  const out: Notice[] = []
  if (report && !t.platforms.includes(report.engine.os)) out.push({ kind: 'platform', windows: t.platforms.includes('windows') })
  for (const id of t.requires) {
    out.push({ kind: 'requires', id, tool: statusOf(report, id), checked: report !== null })
    if (AGENT_SETUP_IDS.has(id)) out.push({ kind: 'agentSetup' })
  }
  return out
}
