export function refuseNoSandboxEnvironment(deps: {
  app: { isPackaged: boolean; whenReady(): Promise<unknown>; exit(code: number): void }
  dialog: { showMessageBox(options: { type: string; message: string; detail: string }): Promise<unknown> }
  env: Record<string, string | undefined>
  argv: string[]
  log: (line: string) => void
}): boolean
