import type { MessageKey } from './i18n'
import { en } from './i18n/en'

// F2.11 capability report (ADR-0025), read only through the two allowlisted routes.

export interface CapabilityTool {
  id: string
  kind: string
  status: string
  version: string
  reason: string
  /** Adapter capabilities, additive in report version 1 (ADR-0109); a missing field means unknown, not false. */
  streaming?: boolean
  structured_output?: boolean
  usage_reporting?: boolean
}

export interface CapabilityReport {
  version: number
  checked_at: string
  /** `max_concurrency` is additive in report version 1 (ADR-0064); a missing field means unknown. Read it through `engineMaxConcurrency`. */
  engine: { version: string; os: string; arch: string; max_concurrency?: { default: number; limit: number } }
  tools: CapabilityTool[]
}

/** What the capability screens show: setup's agent step and the Settings Engine, Agents and About panes. */
export type CapabilityView = { state: 'loading' } | { state: 'loaded'; report: CapabilityReport; refreshing: boolean } | { state: 'failed'; status: number } | { state: 'disconnected' }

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
 * The one tone of a report row, shared by Welcome and Settings (F2.5f, issue #220,
 * owner decision D1). A missing agent adapter is a warning; an agent CLI has no
 * adapter in any case and Docker is optional, so their absence is neutral. An
 * unknown status is neutral, never "ok".
 */
export function rowTone(tool: Pick<CapabilityTool, 'id' | 'kind' | 'status'>): RowTone {
  const tone = TONES[tool.status] ?? 'off'
  if (tone !== 'warn') return tone
  return tool.kind === 'agent_cli' || tool.id === 'docker' ? 'off' : tone
}

/** How a read ended: a report, an answer that is not one, or no engine to ask. */
export type CapabilityResult = { kind: 'ok'; report: CapabilityReport } | { kind: 'failed'; status: number } | { kind: 'unreachable' }

function isReport(b: unknown): b is CapabilityReport {
  const r = b as CapabilityReport | null
  return !!r && typeof r === 'object' && typeof r.version === 'number' && typeof r.checked_at === 'string' && !!r.engine && typeof r.engine.version === 'string' && Array.isArray(r.tools) && r.tools.every((t) => t && typeof t.id === 'string' && typeof t.status === 'string')
}

async function read(method: 'GET' | 'POST', path: string, body?: unknown): Promise<CapabilityResult> {
  let r
  try {
    r = await window.tarmind.request<CapabilityReport>(method, path, body)
  } catch {
    return { kind: 'unreachable' }
  }
  return r.status === 200 && isReport(r.body) ? { kind: 'ok', report: r.body } : { kind: 'failed', status: r.status }
}

export const getCapabilities = (): Promise<CapabilityResult> => read('GET', '/capabilities')
export const checkCapabilities = (): Promise<CapabilityResult> => read('POST', '/capabilities/check', {})

// A status, reason or id this version does not know is shown verbatim with a
// neutral glyph and is never treated as available.

const has = (k: string): k is MessageKey => Object.prototype.hasOwnProperty.call(en, k)

export type Glyph = 'ok' | 'about' | 'idle' | 'error' | 'blocked' | 'warning' | 'help'
const GLYPHS: Record<string, Glyph> = {
  available: 'ok',
  detected_no_adapter: 'about',
  not_configured: 'idle',
  missing: 'error',
  unsupported_platform: 'blocked',
  unsupported_version: 'blocked',
  error: 'warning',
}

export interface RowText {
  /** Product name, or the id as received. */
  name: { key: MessageKey } | { raw: string }
  /** Status word, or the status as received. */
  status: { key: MessageKey } | { raw: string }
  glyph: Glyph
  known: boolean
  /** One sentence on what the status means. */
  meaning: MessageKey
  /** What still works; absent for `available`. */
  still?: MessageKey
}

// notConfigured and foundOnPath are for an adapter row without a binary. The
// engine reports such a row for Codex; Settings, Agents shows the other adapters'
// plain CLI rows that way too (`settingsTool`, F2.14).
type AdapterMeaning = Record<'available' | 'missing' | 'version' | 'platform', MessageKey> & Partial<Record<'notConfigured' | 'foundOnPath', MessageKey>>

// Agent adapters the engine can be composed with; each id needs its cap.meaning.<id>.* copy.
const ADAPTER_MEANING: Record<string, AdapterMeaning> = {
  codex: { available: 'cap.meaning.codex.available', notConfigured: 'cap.meaning.codex.notConfigured', foundOnPath: 'cap.meaning.codex.foundOnPath', missing: 'cap.meaning.codex.missing', version: 'cap.meaning.codex.version', platform: 'cap.meaning.codex.platform' },
  claude: { available: 'cap.meaning.claude.available', notConfigured: 'cap.meaning.claude.notConfigured', foundOnPath: 'cap.meaning.claude.foundOnPath', missing: 'cap.meaning.claude.missing', version: 'cap.meaning.claude.version', platform: 'cap.meaning.claude.platform' },
  'cursor-agent': { available: 'cap.meaning.cursor-agent.available', notConfigured: 'cap.meaning.cursor-agent.notConfigured', foundOnPath: 'cap.meaning.cursor-agent.foundOnPath', missing: 'cap.meaning.cursor-agent.missing', version: 'cap.meaning.cursor-agent.version', platform: 'cap.meaning.cursor-agent.platform' },
  gemini: { available: 'cap.meaning.gemini.available', notConfigured: 'cap.meaning.gemini.notConfigured', foundOnPath: 'cap.meaning.gemini.foundOnPath', missing: 'cap.meaning.gemini.missing', version: 'cap.meaning.gemini.version', platform: 'cap.meaning.gemini.platform' },
  grok: { available: 'cap.meaning.grok.available', notConfigured: 'cap.meaning.grok.notConfigured', foundOnPath: 'cap.meaning.grok.foundOnPath', missing: 'cap.meaning.grok.missing', version: 'cap.meaning.grok.version', platform: 'cap.meaning.grok.platform' },
  copilot: { available: 'cap.meaning.copilot.available', notConfigured: 'cap.meaning.copilot.notConfigured', foundOnPath: 'cap.meaning.copilot.foundOnPath', missing: 'cap.meaning.copilot.missing', version: 'cap.meaning.copilot.version', platform: 'cap.meaning.copilot.platform' },
  opencode: { available: 'cap.meaning.opencode.available', notConfigured: 'cap.meaning.opencode.notConfigured', foundOnPath: 'cap.meaning.opencode.foundOnPath', missing: 'cap.meaning.opencode.missing', version: 'cap.meaning.opencode.version', platform: 'cap.meaning.opencode.platform' },
}

/** The check_confinement row (F3.9f): what a protected test command gets on this computer. */
function confinementMeaning(t: CapabilityTool): { meaning: MessageKey; still?: MessageKey } {
  if (t.status === 'available') return { meaning: t.reason === 'localhost_unavailable' ? 'cap.reason.localhost_unavailable' : 'cap.meaning.check_confinement.available' }
  const still = 'cap.still.noProtected'
  if (t.status === 'unsupported_platform') return { meaning: 'cap.meaning.check_confinement.platform', still }
  if (t.status !== 'error') return { meaning: 'cap.meaning.unknown' }
  const lacking = ['no_write_limit', 'no_network_limit', 'no_credential_limit'].includes(t.reason)
  return { meaning: lacking ? (`cap.reason.${t.reason}` as MessageKey) : 'cap.meaning.check_confinement.error', still }
}

function meaningOf(t: CapabilityTool): { meaning: MessageKey; still?: MessageKey } {
  const s = t.status
  if (t.id === 'check_confinement' && t.kind === 'tool') return confinementMeaning(t)
  if (s === 'error') return { meaning: 'cap.meaning.error', still: t.id === 'git' ? 'cap.still.shell' : t.id === 'shell' ? 'cap.still.noShell' : t.id === 'docker' ? undefined : t.kind === 'agent_cli' ? 'cap.still.cli' : 'cap.still.noDesktopAgents' }
  if (t.id === 'git' && t.kind === 'tool') {
    if (s === 'available') return { meaning: 'cap.meaning.git.available' }
    if (s === 'missing' && t.reason === 'developer_tools_missing') return { meaning: 'cap.meaning.git.devtools', still: 'cap.still.shell' }
    if (s === 'missing') return { meaning: 'cap.meaning.git.missing', still: 'cap.still.shell' }
    if (s === 'unsupported_platform') return { meaning: 'cap.meaning.git.platform', still: 'cap.still.shell' }
  }
  const adapter = t.kind === 'agent_adapter' ? ADAPTER_MEANING[t.id] : undefined
  if (adapter) {
    if (s === 'available') return { meaning: adapter.available }
    if (s === 'not_configured' && t.reason === 'found_on_path' && adapter.foundOnPath) return { meaning: adapter.foundOnPath, still: 'cap.still.noDesktopAgents' }
    if (s === 'not_configured' && adapter.notConfigured) return { meaning: adapter.notConfigured, still: 'cap.still.noDesktopAgents' }
    if (s === 'missing') return { meaning: adapter.missing, still: 'cap.still.noDesktopAgents' }
    if (s === 'unsupported_version') return { meaning: adapter.version, still: 'cap.still.noDesktopAgents' }
    if (s === 'unsupported_platform') return { meaning: adapter.platform, still: 'cap.still.noDesktopAgents' }
  }
  if (t.id === 'shell' && t.kind === 'tool') {
    if (s === 'available') return { meaning: 'cap.meaning.shell.available' }
    if (s === 'missing') return { meaning: 'cap.meaning.shell.missing', still: 'cap.still.noShell' }
    if (s === 'unsupported_platform') return { meaning: 'cap.meaning.shell.platform', still: 'cap.still.noShell' }
  }
  if (t.id === 'docker' && t.kind === 'tool') {
    if (s === 'available') return { meaning: 'cap.meaning.docker.available' }
    if (s === 'missing') return { meaning: 'cap.meaning.docker.missing' }
  }
  if (t.kind === 'agent_cli') {
    if (s === 'detected_no_adapter') return { meaning: 'cap.meaning.cli.found', still: 'cap.still.cli' }
    if (s === 'missing') return { meaning: 'cap.meaning.cli.missing', still: 'cap.still.cli' }
  }
  return { meaning: 'cap.meaning.unknown' }
}

/** The catalogue's product name of a tool id, or the id as received. */
export function toolName(id: string): RowText['name'] {
  const key = `cap.tool.${id}`
  return has(key) ? { key } : { raw: id }
}

export function rowText(t: CapabilityTool): RowText {
  const statusKey = `cap.status.${t.status}`
  const known = has(statusKey)
  return {
    name: toolName(t.id),
    status: known ? { key: statusKey } : { raw: t.status },
    glyph: known ? GLYPHS[t.status] ?? 'help' : 'help',
    known,
    ...meaningOf(t),
  }
}

/** The explanation for a reason code, when this version knows it; the code itself is always shown verbatim. */
export function reasonKey(reason: string): MessageKey | undefined {
  const k = `cap.reason.${reason}`
  return has(k) ? k : undefined
}

const positiveInt = (n: unknown): n is number => typeof n === 'number' && Number.isInteger(n) && n > 0

/**
 * The engine's max concurrency (ADR-0064) when the report carries a usable one.
 * Anything but two positive integers with default <= limit is "unknown" (`null`): a bad value never
 * fails the report or throws.
 */
export function engineMaxConcurrency(report: CapabilityReport | null | undefined): { default: number; limit: number } | null {
  const m: unknown = report?.engine?.max_concurrency
  if (!m || typeof m !== 'object') return null
  const { default: d, limit } = m as Record<string, unknown>
  return positiveInt(d) && positiveInt(limit) && d <= limit ? { default: d, limit } : null
}

/** The report row for a tool id; `undefined` means the report does not list it (or there is no report). */
export function statusOf(report: CapabilityReport | null, id: string): CapabilityTool | undefined {
  return report?.tools.find((t) => t.id === id)
}

export const WELCOME_KEY ='tarmind.welcome.v1'

function safeStorage(): Storage | undefined {
  try {
    return typeof localStorage === 'undefined' ? undefined : localStorage
  } catch {
    return undefined
  }
}

/** True when the welcome screen was completed. Missing or throwing storage means "not completed". */
export function welcomeDone(storage: Pick<Storage, 'getItem'> | undefined = safeStorage()): boolean {
  try {
    return storage?.getItem(WELCOME_KEY) === 'done'
  } catch {
    return false
  }
}

/** Records completion. Unavailable storage is silent: the screen then opens again next launch. */
export function markWelcomeDone(storage: Pick<Storage, 'setItem'> | undefined = safeStorage()): void {
  try {
    storage?.setItem(WELCOME_KEY, 'done')
  } catch {
    // Session-only completion.
  }
}
