import type { CapabilityReport } from './capabilities'
import type { MessageKey } from './i18n'
import type { TemplateAgent } from './templateAgent'
import { TEMPLATES, templateDraft, templatesFor, type TemplateEntry } from './templates'

// Pure model of the three-step setup (F2.11 requirements 9 to 11, ADR-0087).
// The agent rows of step 2 are in setupAgents.ts.

export const SETUP_STEPS = ['welcome', 'agents', 'graph'] as const
export type SetupStep = (typeof SETUP_STEPS)[number]

// The one agent graph is offered only with an agent that has all it needs to sign in (ADR-0089).
/** The graphs setup offers, out of all templates. Their order and the suggested one come from `templatesFor`. */
export const SETUP_GRAPHS = ['parallel-shell', 'parallel-windows', 'human-approval', 'human-approval-windows', 'fix-issue'] as const

/** Start from scratch: the empty graph, always offered. */
export const BLANK = 'blank'

/** The title and the one sentence of a card, by template id. A graph's title is the picker's. */
export const SETUP_GRAPH_TEXT: Record<string, { title: MessageKey; text: MessageKey }> = {
  'parallel-shell': { title: 'templates.parallel-shell.title', text: 'setup.graph.parallel.text' },
  'parallel-windows': { title: 'templates.parallel-windows.title', text: 'setup.graph.parallel.text' },
  'human-approval': { title: 'templates.human-approval.title', text: 'setup.graph.approval.text' },
  'human-approval-windows': { title: 'templates.human-approval-windows.title', text: 'setup.graph.approval.text' },
  'fix-issue': { title: 'templates.fix-issue.title', text: 'setup.graph.fix.text' },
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

/** The template's tools are all usable here: Git from the report, `agent` only with one ready to fill in. */
function usable(e: TemplateEntry, report: CapabilityReport, agent: TemplateAgent | null): boolean {
  if (!e.platforms.includes(report.engine.os)) return false
  return e.requires.every((id) => (id === 'agent' ? agent !== null : report.tools.some((t) => t.id === id && t.status === 'available')))
}

/**
 * The cards of the last step: only graphs that run on the engine's system and,
 * for an agent graph, only with an agent ready (`readyAgent`). Blank is always last.
 * Without a report nothing is known about the system, so only Blank is offered.
 */
export function setupCards(report: CapabilityReport | null, agent: TemplateAgent | null = null): SetupCard[] {
  const { list, suggested } = templatesFor(report?.engine.os)
  const offered: readonly string[] = SETUP_GRAPHS
  const cards = list
    .filter((e) => report && offered.includes(e.id) && usable(e, report, agent))
    .map((e): SetupCard => ({ id: e.id, flow: e.flow, recommended: e.id === suggested, placeholders: e.placeholders }))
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
