export const MAX_NAMES: number
export interface RecordingPreference {
  enabled: boolean
  redactEnv: string[]
  /** "Record file diffs" (ADR-0026); absent in files saved before the switch existed. */
  diffs?: boolean
  /** "Keep full Shell logs" (ADR-0074, F3.5); absent in files saved before the switch existed. */
  shellLogs?: boolean
  /** "Make runs resumable" (F3.3a); absent in files saved before the switch existed. */
  resumable?: boolean
}
export type RecordingSave = { ok: true; settings: RecordingPreference } | { ok: false; code: 'invalid' | 'save_failed'; name?: string }
export interface RecordingSettingsStore {
  load(): RecordingPreference
  save(input: unknown): RecordingSave
}
export function createRecordingSettings(file: string): RecordingSettingsStore
export function validate(input: unknown): { settings: RecordingPreference; invalid?: undefined } | { settings?: undefined; invalid: string }
export function serveFlags(settings: RecordingPreference, env: Record<string, string | undefined>, platform?: string): { args: string[]; recording: boolean; diffs: boolean; shellLogs: boolean; resumable: boolean; missing: string[] }
