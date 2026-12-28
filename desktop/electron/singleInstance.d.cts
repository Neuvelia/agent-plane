export interface SingleInstanceWindow {
  isDestroyed(): boolean
  isMinimized(): boolean
  restore(): void
  show(): void
  focus(): void
}
export interface SingleInstanceDeps {
  app: {
    requestSingleInstanceLock(): boolean
    exit(code: number): void
    on(event: 'second-instance', listener: (...args: unknown[]) => void): unknown
    focus(options: { steal: boolean }): void
  }
  windows(): SingleInstanceWindow[]
  platform: string
}
export function claimSingleInstance(deps: SingleInstanceDeps): boolean
