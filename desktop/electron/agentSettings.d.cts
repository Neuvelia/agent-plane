import type { AgentConfig, AgentEntry, CatalogueRow } from './agents.cjs'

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
  env: { name: string; set: boolean }[]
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

export type AgentChange = { ok: true } | { ok: false; reason: 'unknown_adapter' | 'cancelled' | 'invalid' | 'no_option' | 'not_saved' }

export interface AgentSettingsDeps {
  env: Record<string, string | undefined>
  pickBinary(): Promise<{ canceled: boolean; filePaths: string[] }>
  fs?: typeof import('node:fs')
}

export interface AgentSettings {
  setCatalogue(catalogue: CatalogueRow[] | null): void
  config(): AgentConfig
  started(invalid: string[], used: AgentConfig): void
  markPending(): void
  view(): AgentSettingsView
  chooseBinary(id: unknown): Promise<AgentChange>
  clearBinary(id: unknown): AgentChange
  setModel(id: unknown, model: unknown): AgentChange
  setExtraNames(id: unknown, names: unknown): AgentChange
}

export function createAgentSettings(file: string, deps: AgentSettingsDeps): AgentSettings
export function binaryOf(row: CatalogueRow, entry: AgentEntry | undefined, env: Record<string, string | undefined>): { path: string | null; source: AgentBinarySource }
export function agentNamesOf(row: CatalogueRow, entry: AgentEntry | undefined): string[]
