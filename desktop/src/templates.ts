import agentScopedApproval from '../../.agents/templates/agent-scoped-approval.yaml?raw'
import codeReview from '../../.agents/templates/code-review.yaml?raw'
import dependencyUpdate from '../../.agents/templates/dependency-update.yaml?raw'
import fixIssue from '../../.agents/templates/fix-issue.yaml?raw'
import humanApproval from '../../.agents/templates/human-approval.yaml?raw'
import humanApprovalWindows from '../../.agents/templates/human-approval-windows.yaml?raw'
import index from '../../.agents/templates/index.json'
import modifyTestApprove from '../../.agents/templates/modify-test-approve.yaml?raw'
import parallelShell from '../../.agents/templates/parallel-shell.yaml?raw'
import parallelWindows from '../../.agents/templates/parallel-windows.yaml?raw'
import repoAudit from '../../.agents/templates/repo-audit.yaml?raw'
import shellCheckLoop from '../../.agents/templates/shell-check-loop.yaml?raw'
import twoReviews from '../../.agents/templates/two-reviews.yaml?raw'
import updateDocs from '../../.agents/templates/update-docs.yaml?raw'
import writeTests from '../../.agents/templates/write-tests.yaml?raw'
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
  'write-tests': writeTests,
  'update-docs': updateDocs,
  'two-reviews': twoReviews,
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
  'write-tests': ['human', 'agent', 'human', 'shell'],
  'update-docs': ['human', 'agent', 'human', 'shell'],
  'two-reviews': ['human', 'agent', 'agent', 'human', 'shell'],
  'parallel-windows': ['shell', 'shell', 'shell'],
  'human-approval-windows': ['shell', 'human', 'shell'],
}

/** Picker order (F2.12 requirement 7); `parallel-shell` is the suggested first graph. */
export const TEMPLATE_ORDER = ['parallel-shell', 'shell-check-loop', 'human-approval', 'modify-test-approve', 'agent-scoped-approval', 'fix-issue', 'code-review', 'dependency-update', 'repo-audit', 'write-tests', 'update-docs', 'two-reviews', 'parallel-windows', 'human-approval-windows'] as const
export type TemplateId = (typeof TEMPLATE_ORDER)[number]
export const SUGGESTED: TemplateId = 'parallel-shell'

type IndexEntry = { id: string; requires: string[]; platforms: string[]; placeholders: unknown[] }
export const TEMPLATES: TemplateEntry[] = TEMPLATE_ORDER.flatMap((id) => {
  const e = (index.templates as IndexEntry[]).find((t) => t.id === id)
  const text = TEXT[id]
  return e && text !== undefined ? [{ id, text, requires: [...e.requires], platforms: [...e.platforms], placeholders: e.placeholders.length, flow: [...(FLOW[id] ?? [])] }] : []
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

/** The start screen's cards before "Show all templates" (F2.12 requirement 13), in this order. */
const FEATURED: readonly TemplateId[] = ['fix-issue', 'two-reviews', 'write-tests', 'update-docs', 'code-review', 'human-approval']

/**
 * The start screen's templates: a few first, the rest on request, those of other
 * systems last. Where none of the featured ones runs (Windows), the ones that do are first.
 */
export function startTemplates(os: string | undefined): { first: TemplateEntry[]; rest: TemplateEntry[] } {
  const { list } = templatesFor(os)
  const here = (t: TemplateEntry) => os === undefined || t.platforms.includes(os)
  const featured = FEATURED.flatMap((id) => list.filter((t) => t.id === id && here(t)))
  const first = featured.length > 0 ? featured : list.filter(here)
  return { first, rest: list.filter((t) => !first.includes(t)) }
}

/** Something that is wrong or missing for a template: another system, a tool that is not ready, no AI agent. */
export type Notice = { kind: 'platform'; windows: boolean } | { kind: 'requires'; id: string; tool: CapabilityTool | undefined } | { kind: 'agent' }

/**
 * The notices of one picker entry; nothing is disabled. A template of another
 * system says only that. Otherwise a required tool that is not ready is named,
 * and `agent` in `requires` (any AI agent, ADR-0089) is noted when `agents`,
 * the number of connected ones, is zero. Nothing is said about what is not
 * known: no report, or agents not read yet (null).
 */
export function noticesFor(t: TemplateEntry, report: CapabilityReport | null, agents: number | null = null): Notice[] {
  if (!report) return []
  if (!t.platforms.includes(report.engine.os)) return [{ kind: 'platform', windows: t.platforms.includes('windows') }]
  return t.requires.flatMap((id): Notice[] => {
    if (id === 'agent') return agents === 0 ? [{ kind: 'agent' }] : []
    const tool = statusOf(report, id)
    return tool?.status === 'available' ? [] : [{ kind: 'requires', id, tool }]
  })
}
