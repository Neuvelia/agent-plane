import type { ChildProcess, SpawnOptions } from 'node:child_process'
import type { LoginShellReason } from './agentSettings.cjs'

export interface LoginShellDeps {
  platform: string
  /** Main's own environment: wins over the shell, and gives SHELL. */
  env: Record<string, string | undefined>
  spawn?: (command: string, args: string[], options: SpawnOptions) => ChildProcess
  kill?: (pid: number, signal: string) => void
  timeoutMs?: number
}

export interface LoginShell {
  resolve(names: string[]): Promise<void>
  valuesFor(names: string[]): Record<string, string>
  lookup(name: string): { set: boolean; reason: LoginShellReason | null }
}

export const SCRIPT: string
export const TIMEOUT_MS: number
export function createLoginShell(deps: LoginShellDeps): LoginShell
export function parseOutput(text: string, marker: string, names: string[]): Map<string, string> | null
