export const PREVIEW_BYTES: number
export type ArtifactRead =
  | { state: 'available'; status: number; text: string; shownBytes: number; sizeBytes: number; truncated: boolean }
  | { state: 'missing' | 'corrupt' | 'unknown' | 'invalid' | 'unavailable'; status: number }
export interface ArtifactEndpoint {
  base: string
  token: string
}
export interface ArtifactResponse {
  status: number
  headers: { get(name: string): string | null }
  body: AsyncIterable<Uint8Array> | null
}
export function createArtifactReader(deps: {
  endpoint: () => Promise<ArtifactEndpoint | null>
  fetch: (url: string, init: { headers: Record<string, string>; signal: AbortSignal }) => Promise<ArtifactResponse>
}): { read(runId: unknown, artifactId: unknown): Promise<ArtifactRead> }
