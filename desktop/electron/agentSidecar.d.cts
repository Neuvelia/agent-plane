import type { AgentConfig, CatalogueRow } from './agents.cjs'
import type { AgentBinarySource } from './agentSettings.cjs'
import type { RecordingPreference } from './recording.cjs'

export const USAGE_EXIT: number

export interface SidecarPlan {
  /** Arguments after `serve --store-dir DIR`. */
  args: string[]
  /** The sidecar's whole environment. */
  env: Record<string, string | undefined>
  recording: { recording: boolean; diffs: boolean; shellLogs: boolean; resumable: boolean; missing: string[] }
  configured: { id: string; source: AgentBinarySource; hasOption: boolean }[]
}

export interface PlanInput {
  catalogue: CatalogueRow[] | null
  config: AgentConfig
  env: Record<string, string | undefined>
  recording: RecordingPreference
  exclude: Set<string>
  /** The `--max-concurrency N` pair of F2.5i, or none. */
  concurrency?: string[]
  /** The platform of the app; a resume exists only outside Windows. */
  platform?: string
  /** Values the login shell gave for agent environment names `env` lacks (ADR-0080); used only for those names. */
  login?: Record<string, string>
}

export type RestartResult = { ok: true } | { ok: false; reason: 'busy' | 'runs_active' | 'unknown' | 'failed' }

export function agentEnvNames(catalogue: CatalogueRow[] | null, config: AgentConfig, env: Record<string, string | undefined>): string[]
export function sidecarPlan(input: PlanInput): SidecarPlan
export function startWithFallback(planFor: (exclude: Set<string>) => SidecarPlan, start: (plan: SidecarPlan) => Promise<void>): Promise<{ plan: SidecarPlan; invalid: string[] }>
export function activeRuns(request: (method: string, path: string) => Promise<{ status: number; body: any }>, running: () => boolean): Promise<'none' | 'active' | 'unknown'>
export interface RestartGate {
  requestRestart(): Promise<RestartResult>
  startRun<T>(send: () => Promise<T>): Promise<T | { status: 409; body: { error: { code: 'engine_restarting'; message: string } } }>
  firstStart<T>(run: () => Promise<T>): Promise<T>
}
export function createRestartGate(deps: { activeRuns(): Promise<'none' | 'active' | 'unknown'>; restart(): Promise<void> }): RestartGate
