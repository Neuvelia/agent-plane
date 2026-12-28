export type EngineStateName = 'running' | 'starting' | 'stopped'
export interface EngineState {
  state: () => EngineStateName
  spawned: (child: unknown) => void
  exited: (child: unknown) => void
  start: (run: () => Promise<unknown>) => Promise<void>
  close: () => void
}
export function createEngineState(deps: { publish: (state: EngineStateName) => void }): EngineState
export function stopChild(child: unknown, timeoutMs?: number): Promise<void>
