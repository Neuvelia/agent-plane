/** The core-count port: Node's `os` module, or a fake in tests. */
export interface CoreSource {
  availableParallelism?: () => number
  cpus?: () => unknown[]
}

/** What `execution.json` holds: no file, an unusable file, or the saved value. */
export type SavedConcurrency = { state: 'none' } | { state: 'invalid' } | { state: 'ok'; value: number }

/** The serve arguments of one start; `used` is the value passed, null for no flag. */
export interface ConcurrencyFlag {
  args: string[]
  used: number | null
  clamped: boolean
}

/** `ap:executionSettings` (F2.5i requirement 6). */
export interface ExecutionView {
  saved: number | null
  file: 'none' | 'ok' | 'invalid'
  cores: number | null
  used: number | null
  clamped: boolean
  pending: boolean
}

export type ExecutionSave = { ok: true } | { ok: false; code: 'invalid' | 'save_failed' | 'bound_unknown' }

export type ExecutionApply =
  | { ok: true; applied: 'restarted' | 'failed'; settings: ExecutionView }
  | { ok: true; applied: 'pending'; reason: 'busy' | 'runs_active' | 'unknown'; settings: ExecutionView }
  | { ok: false; code: 'invalid' | 'save_failed' | 'bound_unknown' }

/** The file-system calls the store makes; node:fs by default. */
export interface ExecutionFs {
  readFileSync(file: string, encoding: 'utf8'): string
  writeFileSync(file: string, data: string, options: { mode: number; flag: 'wx' }): void
  renameSync(from: string, to: string): void
  mkdirSync(dir: string, options: { recursive: true }): unknown
  rmSync(file: string, options: { force: true }): void
}

export interface ExecutionSettingsStore {
  startFlag(): ConcurrencyFlag
  started(flag: ConcurrencyFlag): void
  view(): ExecutionView
  inUse(): boolean
  save(value: unknown): ExecutionSave
}

export function coreBound(os: CoreSource): number | null
export function loadSaved(fs: Pick<ExecutionFs, 'readFileSync'>, file: string): SavedConcurrency
export function concurrencyFlag(saved: SavedConcurrency, bound: number | null): ConcurrencyFlag
export function createExecutionSettings(file: string, deps: { os: CoreSource; fs?: ExecutionFs }): ExecutionSettingsStore
export function applyMaxConcurrency(store: ExecutionSettingsStore, gate: { requestRestart(): Promise<{ ok: true } | { ok: false; reason: 'busy' | 'runs_active' | 'unknown' | 'failed' }> }, value: unknown): Promise<ExecutionApply>
