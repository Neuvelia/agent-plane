export interface FindDeps {
  env: Record<string, string | undefined>
  platform: string
  stat?: (file: string) => { isFile(): boolean; mode: number }
}

export function findOnPath(command: string, deps: FindDeps): string | null

export interface ConnectDialogOptions {
  type: 'question'
  buttons: string[]
  defaultId: number
  cancelId: number
  noLink: boolean
  message: string
  detail: string
}

export function connectDialog(name: string, file: string, locale: string): ConnectDialogOptions

export const CONFIRM: number
