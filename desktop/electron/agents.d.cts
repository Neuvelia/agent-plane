export const MAX_FILE_BYTES: number
export const MAX_NAMES: number

/** One row of `agentplane adapters --json` (ADR-0062 decision 2), names only. */
export interface CatalogueRow {
  id: string
  display: string
  binFlag: string
  option: { flag: string; placeholder: string } | null
  providerEnv: string[]
}

export interface AgentEntry {
  path?: string
  model?: string
  env?: string[]
}

export interface AgentConfig {
  adapters: Record<string, AgentEntry>
}

type ExecFile = (file: string, args: string[], options: { env: Record<string, string>; timeout: number; maxBuffer: number; windowsHide: boolean }, callback: (err: Error | null, stdout: string | Buffer) => void) => unknown

export function parseCatalogue(text: string): CatalogueRow[] | null
export function readCatalogue(binary: string, deps?: { execFile?: ExecFile }): Promise<CatalogueRow[] | null>
export function catalogueNames(catalogue: CatalogueRow[]): string[]
/** The provider catalogue's names, stripped from the sidecar's environment when the table read failed. */
export const KNOWN_PROVIDER_ENV: readonly string[]
export function normalizeNames(names: unknown): string[] | null
export function validPath(value: unknown): boolean
export function validModel(value: unknown): boolean
export function validateConfig(doc: unknown): AgentConfig | null
export function fitsCatalogue(config: AgentConfig, catalogue: CatalogueRow[]): boolean
export function loadConfig(file: string, io?: typeof import('node:fs')): { config: AgentConfig; ignored: boolean }
export function saveConfig(file: string, config: AgentConfig, io?: typeof import('node:fs')): boolean
export function isSet(env: Record<string, string | undefined>, name: string): boolean
