export const ACT_DELAY_MS: number
export const PERMISSION_MS: number
export const SAVE_TIMEOUT_MS: number
export function leaveDialog(action: 'close' | 'reload', late?: boolean): { type: 'warning'; buttons: string[]; defaultId: number; cancelId: number; noLink: boolean; message: string; detail: string }
export function revealWindow(win: { isDestroyed(): boolean; isMinimized(): boolean; restore(): void; show(): void }): void
export interface LeaveGuardDeps {
  asking(): void
  ask(options: ReturnType<typeof leaveDialog>): Promise<{ response: number }>
  requestSave(id: number): void
  close(): void
  destroy(): void
  reload(): void
  stop(): void
}
export function createLeaveGuard(deps: LeaveGuardDeps): {
  setUnsaved(value: unknown): void
  closeRequested(event: { preventDefault(): void }): void
  preventUnload(event: { preventDefault(): void }): void
  reloadStarted(): void
  loadStopped(): void
  answerSave(id: unknown, ok: unknown): void
  pageGone(): void
}
