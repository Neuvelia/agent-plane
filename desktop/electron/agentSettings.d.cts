import type { AgentConfig, AgentEntry, CatalogueRow } from './agents.cjs'
import type { RestartGate } from './agentSidecar.cjs'

/** Why the login shell could not be read (ADR-0080 decision 3). */
export type LoginShellReason = 'no_shell' | 'unsupported_shell' | 'timed_out' | 'exit_failed' | 'unreadable'

export interface AgentEnvView {
  name: string
  set: boolean
  reason?: LoginShellReason
}

export type AgentBinarySource = 'chosen' | 'env_fallback' | 'none'

/** One Settings, Agents row as the renderer sees it: no path, no environment value. */
export interface AgentRowView {
  id: string
  display: string
  /** Base name of the binary, never the path. */
  file: string | null
  source: AgentBinarySource
  option: { placeholder: string } | null
  model: string | null
  extraNames: string[]
  /** The provider's key names; any one of them signs the agent in. */
  providerNames?: string[]
  /** `reason`: why the login shell gave nothing for a name that is not set (ADR-0080). */
  env: AgentEnvView[]
  /** serve refused this row's configuration at the last start (exit 2); it runs without it. */
  invalid: boolean
}

export interface AgentSettingsView {
  /** `failed`: `agentplane adapters --json` did not answer; the sidecar runs no adapter. */
  catalogue: 'unread' | 'ok' | 'failed'
  /** agents.json exists but was rejected as a whole and counts as nothing configured. */
  ignored: boolean
  /** A saved change waits for a sidecar restart. */
  pending: boolean
  adapters: AgentRowView[]
}

export type AgentChange = { ok: true } | { ok: false; reason: 'unknown_adapter' | 'cancelled' | 'not_found' | 'invalid' | 'no_option' | 'not_saved' }

export interface AgentSettingsDeps {
  env: Record<string, string | undefined>
  pickBinary(): Promise<{ canceled: boolean; filePaths: string[] }>
  platform?: string
  stat?: (file: string) => { isFile(): boolean; mode: number }
  confirmConnect?(display: string, path: string): Promise<boolean>
  loginShell?: { lookup(name: string): { set: boolean; reason: LoginShellReason | null } }
  fs?: typeof import('node:fs')
}

export interface AgentSettings {
  setCatalogue(catalogue: CatalogueRow[] | null): void
  config(): AgentConfig
  started(invalid: string[], used: AgentConfig): void
  markPending(): void
  view(): AgentSettingsView
  chooseBinary(id: unknown): Promise<AgentChange>
  connectFound(id: unknown): Promise<AgentChange>
  clearBinary(id: unknown): AgentChange
  setModel(id: unknown, model: unknown): AgentChange
  setExtraNames(id: unknown, names: unknown): AgentChange
}

export type AppliedChange = Exclude<AgentChange, { ok: true }> | { ok: true; applied: 'restarted' | 'pending' | 'failed'; settings: AgentSettingsView }

export function applyChange(settings: Pick<AgentSettings, 'markPending' | 'view'>, gate: Pick<RestartGate, 'requestRestart'>, result: AgentChange): Promise<AppliedChange>
export function createAgentSettings(file: string, deps: AgentSettingsDeps): AgentSettings
export function binaryOf(row: CatalogueRow, entry: AgentEntry | undefined, env: Record<string, string | undefined>): { path: string | null; source: AgentBinarySource }
export function agentNamesOf(row: CatalogueRow, entry: AgentEntry | undefined): string[]
