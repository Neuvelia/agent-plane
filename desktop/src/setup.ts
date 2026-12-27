import type { CapabilityReport } from './capabilities'
import type { MessageKey } from './i18n'
import { SUGGESTED, TEMPLATES, templateDraft, type TemplateEntry } from './templates'

// Pure model of the three-step setup (F2.11 requirements 9 to 11, ADR-0087).
// The agent rows of step 2 are in setupAgents.ts.

export const SETUP_STEPS = ['welcome', 'agents', 'graph'] as const
export type SetupStep = (typeof SETUP_STEPS)[number]

/**
 * The graphs setup may offer, in card order. An id the build does not bundle is
 * skipped, so the Windows twins appear once their templates are there.
 */
export const SETUP_GRAPHS = ['parallel-shell', 'parallel-windows', 'human-approval', 'human-approval-windows', 'dependency-update', 'fix-issue-claude'] as const

/** Start from scratch: the empty graph, always offered. */
export const BLANK = 'blank'

/** The title and the one sentence of a card, by template id. */
export const SETUP_GRAPH_TEXT: Record<string, { title: MessageKey; text: MessageKey }> = {
  'parallel-shell': { title: 'setup.graph.parallel.title', text: 'setup.graph.parallel.text' },
  'parallel-windows': { title: 'setup.graph.parallel.title', text: 'setup.graph.parallel.text' },
  'human-approval': { title: 'setup.graph.approval.title', text: 'setup.graph.approval.text' },
  'human-approval-windows': { title: 'setup.graph.approval.title', text: 'setup.graph.approval.text' },
  'dependency-update': { title: 'setup.graph.deps.title', text: 'setup.graph.deps.text' },
  'fix-issue-claude': { title: 'setup.graph.fix.title', text: 'setup.graph.fix.text' },
  [BLANK]: { title: 'setup.graph.blank.title', text: 'setup.graph.blank.text' },
}

export interface SetupCard {
  id: string
  /** Node types in file order; empty for Blank. */
  flow: string[]
  recommended: boolean
  /** The person has to choose a folder before it runs. */
  placeholders: number
}

/** The template's tools are all usable here: Git from the report, an agent only when connected. */
function usable(e: TemplateEntry, report: CapabilityReport, connected: ReadonlySet<string>): boolean {
  if (!e.platforms.includes(report.engine.os)) return false
  return e.requires.every((id) => (id === 'git' ? report.tools.some((t) => t.id === 'git' && t.status === 'available') : connected.has(id)))
}

/**
 * The cards of the last step: only graphs that run on the engine's system and,
 * for an agent graph, only with its agent connected. Blank is always last.
 * Without a report nothing is known about the system, so only Blank is offered.
 */
export function setupCards(report: CapabilityReport | null, connected: ReadonlySet<string> = new Set(), templates: readonly TemplateEntry[] = TEMPLATES): SetupCard[] {
  const cards = SETUP_GRAPHS.flatMap((id): SetupCard[] => {
    const e = templates.find((t) => t.id === id)
    if (!e || !report || !usable(e, report, connected)) return []
    return [{ id, flow: e.flow, recommended: false, placeholders: e.placeholders }]
  })
  const first = cards[0]
  if (first && (first.id === SUGGESTED || first.id === 'parallel-windows')) first.recommended = true
  return [...cards, { id: BLANK, flow: [], recommended: false, placeholders: 0 }]
}

/** The picked card: the person's choice while it is offered, else the recommended graph, else Blank. */
export function chosenCard(picked: string | null, cards: readonly SetupCard[]): string {
  if (picked && cards.some((c) => c.id === picked)) return picked
  return cards.find((c) => c.recommended)?.id ?? BLANK
}

/** What the last step creates: Blank (no draft maker) or the picked template's draft. */
export type SetupDraft = { usable: true; make: ((label: string) => string | null) | undefined } | { usable: false }

/**
 * The graph the primary action of the last step creates. A template that is
 * missing from the build, or whose text cannot take a new id, is unusable, so
 * the action is disabled instead of creating the wrong graph.
 */
export function setupDraft(choice: string, templates: readonly TemplateEntry[] = TEMPLATES): SetupDraft {
  if (choice === BLANK) return { usable: true, make: undefined }
  const entry = templates.find((t) => t.id === choice)
  if (!entry || templateDraft(entry, 'probe.yaml') === null) return { usable: false }
  return { usable: true, make: (label) => templateDraft(entry, label) }
}
