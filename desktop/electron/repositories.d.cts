export const MAX: number

/** `unknown` means the engine has not answered (not running, timeout); it is never shown as ready. */
export type RepositoryStatus = 'ready' | 'missing' | 'not_accessible' | 'not_git_repository' | 'not_repository_root' | 'no_commit' | 'git_unavailable' | 'unknown'

export interface RepositoryEntry {
  id: string
  label: string
  status: RepositoryStatus
  /** The canonical root, for display only. */
  path: string
}

export interface RepositoryList {
  items: RepositoryEntry[]
  /** `reset`: the stored file was unreadable, corrupt or of another version and was loaded as empty. Cleared by the next successful write. */
  notice: 'reset' | null
}

export type RepositoryRefusal = Exclude<RepositoryStatus, 'ready' | 'unknown'>
export type RepositoryAddResult =
  | { ok: true; entry: RepositoryEntry }
  | { ok: false; reason: 'cancelled' | 'unknown' | 'too_many' | 'not_saved' | RepositoryRefusal }
export type RepositoryRemoveResult = { ok: true } | { ok: false; reason: 'not_found' | 'not_saved' }

export interface RepositoryDeps {
  request(method: string, path: string, body?: any): Promise<{ status: number; body: any }>
  pickFolder(): Promise<{ canceled: boolean; filePaths: string[] }>
  randomId?: () => string
  now?: () => number
  fs?: typeof import('node:fs')
}

export interface Repositories {
  list(): RepositoryList
  add(): Promise<RepositoryAddResult>
  remove(id: unknown): Promise<RepositoryRemoveResult>
  recheck(): Promise<RepositoryList>
  registerAll(): Promise<RepositoryList>
  /** Call when the sidecar exits: statuses become unknown and grants are dropped. */
  forgetGrants(): void
  /** Main only: never put this on the bridge. */
  rootOf(id: unknown): string | undefined
}

export function createRepositories(file: string, deps: RepositoryDeps): Repositories
