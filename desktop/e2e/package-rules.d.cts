export interface Unpacked {
  kind: 'deb' | 'AppImage'
  root: string
  app: string
  control?: string
  /** The output of `dpkg-deb -c`, for a .deb. */
  listing?: string
  version: string
  arch: string
}
export function findViolations(unpacked: Unpacked): string[]
export function listFiles(root: string): { path: string; mode: number; size: number; link: boolean }[]
export function maintainerScript(template: string): string
export function squashfsOffset(file: string): number
