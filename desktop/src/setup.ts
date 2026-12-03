import { statusOf, type CapabilityReport, type CapabilityTool } from './capabilities'
import type { MessageKey } from './i18n'
import { noticesFor, SUGGESTED, TEMPLATES, templateDraft, type Notice, type TemplateEntry } from './templates'

// Pure model of the four-step setup (canvas "Setup, revised"). The views only
// render what these functions decide; nothing here reads the bridge.

export const SETUP_STEPS = ['welcome', 'check', 'agents', 'graph'] as const
export type SetupStep = (typeof SETUP_STEPS)[number]

/** How a capability row is drawn: a glyph shape and a status colour, always next to the status word. */
export type RowTone = 'ok' | 'warn' | 'off' | 'bad'

const TONES: Record<string, RowTone> = {
  available: 'ok',
  not_configured: 'warn',
  missing: 'warn',
  unsupported_version: 'warn',
  detected_no_adapter: 'off',
  unsupported_platform: 'off',
  error: 'bad',
}

/**
 * The tone of a report row; an unknown status is neutral, never "ok". An agent
 * CLI has no adapter in any case and Docker is optional, so their absence is
 * neutral rather than a warning.
 */
export function rowTone(tool: Pick<CapabilityTool, 'id' | 'kind' | 'status'>): RowTone {
  const tone = TONES[tool.status] ?? 'off'
  if (tone !== 'warn') return tone
  return tool.kind === 'agent_cli' || tool.id === 'docker' ? 'off' : tone
}

export type CheckState = { state: 'loading' } | { state: 'loaded'; report: CapabilityReport; refreshing: boolean } | { state: 'failed'; status: number } | { state: 'disconnected' }

export interface Verdict {
  tone: 'ok' | 'warn' | 'bad' | 'busy'
  key: MessageKey
}

/**
 * The one-line answer above the rows. The desktop runs shell, gate and human
 * nodes; agent nodes run from the CLI in this version (F2.11 requirement 11), so
 * the verdict depends on the engine answering and on the shell row only.
 */
export function verdictOf(view: CheckState): Verdict {
  if (view.state === 'loading' || (view.state === 'loaded' && view.refreshing)) return { tone: 'busy', key: 'setup.check.checking' }
  if (view.state === 'disconnected') return { tone: 'bad', key: 'setup.check.lost' }
  if (view.state === 'failed') return { tone: 'bad', key: 'welcome.failed' }
  return statusOf(view.report, 'shell')?.status === 'available' ? { tone: 'ok', key: 'setup.check.ready' } : { tone: 'warn', key: 'setup.check.noShell' }
}

/** Everything in the check settles within this many seconds, the last 0.5 s pop included; strictly under the 3 s of ADR-0048 section 4. */
const MOTION_BUDGET = 2.9
const POP = 0.5
const VERDICT_GAP = 0.3

/**
 * Seconds after the rows mount at which row `i` of `rows` lands; the verdict lands after the last one.
 * The per-row stagger shrinks when there are many rows, so the whole scan still fits the budget.
 */
export function scanDelay(i: number, rows: number) {
  const room = MOTION_BUDGET - POP - VERDICT_GAP - 0.8
  const k = Math.min(1, room / (0.18 * Math.max(1, rows - 1)))
  return { row: 0.2 + i * 0.12 * k, settle: 0.8 + i * 0.18 * k }
}
export const verdictDelay = (rows: number) => scanDelay(Math.max(0, rows - 1), rows).settle + VERDICT_GAP

/** Onboarding cards: the suggested graph, one agent graph, one human graph and Blank. */
export const SETUP_TEMPLATES = [SUGGESTED, 'dependency-update', 'human-approval'] as const
export const BLANK = 'blank'

export interface SetupCard {
  id: string
  /** Node types in file order; empty for Blank. */
  flow: string[]
  /** Suggested, and its commands run on the engine's system. */
  recommended: boolean
  placeholders: number
  agent: boolean
  /** False when the report says the engine's system cannot run this template's commands. */
  platformOk: boolean
  /** The F2.12 "Needs <tool>: <status>" notices. They inform; nothing is disabled. */
  needs: Extract<Notice, { kind: 'requires' }>[]
}

/**
 * The cards of the last step, with the same notices as the F2.12 picker from the
 * capability report (null while there is none). The agent-only notice is left
 * out: every agent card already says its agent runs from the CLI.
 */
export function setupCards(report: CapabilityReport | null = null, templates: readonly TemplateEntry[] = TEMPLATES): SetupCard[] {
  const cards = SETUP_TEMPLATES.flatMap((id): SetupCard[] => {
    const e = templates.find((t) => t.id === id)
    if (!e) return []
    const notices = noticesFor(e, report)
    const platformOk = !notices.some((n) => n.kind === 'platform')
    const needs = notices.filter((n): n is Extract<Notice, { kind: 'requires' }> => n.kind === 'requires')
    return [{ id, flow: e.flow, recommended: id === SUGGESTED && platformOk, placeholders: e.placeholders, agent: e.flow.includes('agent'), platformOk, needs }]
  })
  return [...cards, { id: BLANK, flow: [], recommended: false, placeholders: 0, agent: false, platformOk: true, needs: [] }]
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

/**
 * The command shown on the Agents step: run a graph with the Codex adapter from
 * the CLI. `--redact-env` names each set variable an Agent node's
 * `environment_refs` lists; `run --adapter` refuses one that is missing (ADR-0058).
 */
export const CLI_COMMAND = 'agentplane run <graph.yaml> --adapter codex --codex-bin <path> --redact-env <NAME>'
