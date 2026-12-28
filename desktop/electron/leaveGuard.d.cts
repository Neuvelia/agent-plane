export const ACT_DELAY_MS: number
export const PERMISSION_MS: number
export const SAVE_TIMEOUT_MS: number
export function leaveDialog(action: 'close' | 'reload'): { type: 'warning'; buttons: string[]; defaultId: number; cancelId: number; noLink: boolean; message: string; detail: string }
export interface LeaveGuardDeps {
  ask(options: ReturnType<typeof leaveDialog>): Promise<{ response: number }>
  requestSave(id: number): void
  close(): void
  destroy(): void
  reload(): void
}
export function createLeaveGuard(deps: LeaveGuardDeps): {
  closeRequested(): void
  preventUnload(event: { preventDefault(): void }): void
  answerSave(id: unknown, ok: unknown): void
  unresponsive(): void
  pageGone(): void
}
