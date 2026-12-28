export type EngineStateName = 'running' | 'starting' | 'stopped'
export interface EngineState {
  state: () => EngineStateName
  report: () => EngineStateName | 'recovering'
  restarting: () => boolean
  spawned: (child: unknown) => void
  exited: (child: unknown) => void
  start: (run: () => Promise<unknown>) => Promise<void>
  close: () => void
}
export function createEngineState(deps: { publish: (state: EngineStateName) => void }): EngineState
export function limitAnnounce(engine: Pick<EngineState, 'restarting'>, child: { kill: (signal?: string) => unknown }, fail: (err: Error) => void): () => void
export const ANNOUNCE_TIMEOUT_MS: number
export function stopChild(child: unknown, timeoutMs?: number): Promise<void>
