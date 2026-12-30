export function binaryName(platform: string): string
export interface SidecarResolution {
  path: string
  source: 'TARMIND_BIN' | 'repo' | 'resources'
  error?: string
}
export function resolveSidecar(deps: {
  platform: string
  repoRoot: string
  env: Record<string, string | undefined>
  exists: (p: string) => boolean
}): SidecarResolution
export function locateSidecar(deps: {
  packaged: boolean
  resourcesPath: string
  platform: string
  repoRoot: string
  env: Record<string, string | undefined>
  exists: (p: string) => boolean
}): SidecarResolution
export function versionMismatch(input: { binary: string; expected: string; reported: string; platform?: string }): string | null
type ExecFileCallback = (err: Error | null, stdout: string | Buffer, stderr: string | Buffer) => void
export function checkSidecarVersion(
  binary: string,
  expected: string,
  deps?: { execFile?: (file: string, args: string[], options: object, callback: ExecFileCallback) => unknown; platform?: string },
): Promise<string | null>
