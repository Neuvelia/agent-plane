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
    getPath(name: 'userData'): string
    whenReady(): Promise<unknown>
    on(event: 'second-instance', listener: (...args: unknown[]) => void): unknown
    focus(options: { steal: boolean }): void
  }
  dialog: { showErrorBox(title: string, content: string): void }
  windows(): SingleInstanceWindow[]
  platform: string
  system?: {
    readlink(file: string): string
    hostname(): string
    pid: number
    kill(pid: number, signal: 0): unknown
  }
}
export function claimSingleInstance(deps: SingleInstanceDeps): boolean
