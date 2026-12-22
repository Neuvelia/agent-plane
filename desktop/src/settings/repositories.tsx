import { useCallback, useEffect, useRef, useState } from 'react'
import type { MessageKey } from '../i18n'
import { useI18n } from '../i18n/context'
import type { RepositoryAddResult, RepositoryEntry, RepositoryList, RepositoryRefusalDetail, RepositoryStatus } from '../types'
import { Button } from '../ui/primitives'
import { Group, Row } from './parts'

// Settings, Repositories (F2.13 slice C, ADR-0063). The list is held by Electron
// main; this view only shows it and asks main to add, remove and re-check by id.
// No bridge call here takes a path: a path is display text. Nothing is derived
// from component state alone: the list is read from main when the section opens.

/** Longest label shown whole (F2.13 requirement 4); a longer one is cut for display only. */
export const LABEL_MAX = 128

export function shortLabel(label: string): string {
  const chars = Array.from(label)
  return chars.length > LABEL_MAX ? `${chars.slice(0, LABEL_MAX).join('')}…` : label
}

/** The word for each status; New run names a status with the same word as Settings. */
export const STATUS_WORD: Record<RepositoryStatus, MessageKey> = {
  ready: 'settings.repositories.status.ready',
  missing: 'settings.repositories.status.missing',
  not_accessible: 'settings.repositories.status.not_accessible',
  not_git_repository: 'settings.repositories.status.not_git_repository',
  not_repository_root: 'settings.repositories.status.not_repository_root',
  no_commit: 'settings.repositories.status.no_commit',
  git_unavailable: 'settings.repositories.status.git_unavailable',
  unknown: 'settings.repositories.status.unknown',
}

/** The remedy of each status that is not `ready` (F2.13 requirement 3). */
const REMEDY: Record<Exclude<RepositoryStatus, 'ready'>, MessageKey> = {
  missing: 'settings.repositories.remedy.missing',
  not_accessible: 'settings.repositories.remedy.not_accessible',
  not_git_repository: 'settings.repositories.remedy.not_git_repository',
  not_repository_root: 'settings.repositories.remedy.not_repository_root',
  no_commit: 'settings.repositories.remedy.no_commit',
  git_unavailable: 'settings.repositories.remedy.git_unavailable',
  unknown: 'settings.repositories.remedy.unknown',
}

// Same word-and-glyph pattern as the agent rows: the status is always text, never colour alone.
const LOOK: Record<RepositoryStatus, { glyph: string; pill: string }> = {
  ready: { glyph: '✓', pill: 'ok' },
  missing: { glyph: '✕', pill: 'bad' },
  not_accessible: { glyph: '⊘', pill: 'wn' },
  not_git_repository: { glyph: '✕', pill: 'wn' },
  not_repository_root: { glyph: '◐', pill: 'wn' },
  no_commit: { glyph: '○', pill: 'wn' },
  git_unavailable: { glyph: '!', pill: 'bad' },
  unknown: { glyph: '?', pill: 'nt' },
}

const known = (s: string): s is RepositoryStatus => Object.prototype.hasOwnProperty.call(LOOK, s)

/** What a failed action tells the person: an add result that is not `cancelled`, or a call that threw. */
export type Failure = Exclude<Extract<RepositoryAddResult, { ok: false }>['reason'], 'cancelled'> | 'failed' | 'remove_failed' | 'check_failed'

const FAILURE_KEY: Record<'unknown' | 'too_many' | 'not_saved' | 'failed' | 'remove_failed' | 'check_failed', MessageKey> = {
  unknown: 'settings.repositories.add.unknown',
  too_many: 'settings.repositories.add.too_many',
  not_saved: 'settings.repositories.add.not_saved',
  failed: 'settings.repositories.failed',
  remove_failed: 'settings.repositories.remove.failed',
  check_failed: 'settings.repositories.check.failed',
}

export interface Repositories {
  items: RepositoryEntry[] | null
  notice: boolean
  loadFailed: boolean
  busy: boolean
  failure: Failure | null
  /** The engine message (and, for not_repository_root, the root folder name) of the last refused add. */
  detail: RepositoryRefusalDetail
  add: () => void
  remove: (id: string) => void
  check: () => void
  reload: () => void
}

/** Runs a bridge call; a missing or throwing bridge is a failure, never an empty or successful answer. */
async function attempt<T>(call: () => Promise<T>): Promise<T | null> {
  try {
    return await call()
  } catch {
    return null
  }
}

/** The list with `entry` in it once: a folder that is already listed comes back as its existing entry. */
export function upsert(all: RepositoryEntry[], entry: RepositoryEntry): RepositoryEntry[] {
  return all.some((e) => e.id === entry.id) ? all.map((e) => (e.id === entry.id ? entry : e)) : [...all, entry]
}

interface Actions {
  /** Reads the list from main. */
  load: () => Promise<void>
  show: (list: RepositoryList) => void
  hasList: () => boolean
  setItems: (update: (all: RepositoryEntry[]) => RepositoryEntry[]) => void
  setNotice: (on: boolean) => void
  setDetail: (detail: RepositoryRefusalDetail) => void
}

/** The three actions, each answering with the failure to show or null. Every one goes through the id-only bridge. */
function actions(a: Actions) {
  return {
    add: async (): Promise<Failure | null> => {
      const result = await attempt(() => window.agentplane.addRepository())
      if (!result) return 'failed'
      if (!result.ok) {
        a.setDetail({ rootLabel: result.rootLabel, message: result.message })
        return result.reason === 'cancelled' ? null : result.reason
      }
      // The first read failed: one row must not stand for a list main holds more of, so read it all.
      if (a.hasList()) a.setItems((all) => upsert(all, result.entry))
      else await a.load()
      a.setNotice(false)
      return null
    },
    remove: async (id: string): Promise<Failure | null> => {
      const result = await attempt(() => window.agentplane.removeRepository(id))
      if (result?.ok) {
        a.setItems((all) => all.filter((e) => e.id !== id))
        return null
      }
      if (!result) return 'remove_failed'
      // Not found: the entry is gone already, so read the list again; that is not a failure.
      if (result.reason === 'not_found') {
        await a.load()
        return null
      }
      return 'remove_failed'
    },
    check: async (): Promise<Failure | null> => {
      const list = await attempt(() => window.agentplane.recheckRepositories())
      if (!list) return 'check_failed'
      a.show(list)
      return null
    },
  }
}

export function useRepositories(lost = false): Repositories {
  const [items, setItems] = useState<RepositoryEntry[] | null>(null)
  const [notice, setNotice] = useState(false)
  const [loadFailed, setLoadFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<Failure | null>(null)
  const [detail, setDetail] = useState<RepositoryRefusalDetail>({})
  const alive = useRef(true)
  const working = useRef(false)
  const current = useRef<RepositoryEntry[] | null>(null)
  current.current = items

  const show = useCallback((list: RepositoryList) => {
    setItems(list.items)
    setNotice(list.notice === 'reset')
  }, [])
  const load = useCallback(async () => {
    const list = await attempt(() => window.agentplane.repositories())
    if (!alive.current) return
    setLoadFailed(!list)
    if (list) show(list)
  }, [show])
  useEffect(() => {
    alive.current = true
    void load()
    return () => {
      alive.current = false
    }
  }, [load])
  // The engine came back after the app saw it lost: main registered every entry again, so read the list again.
  const wasLost = useRef(lost)
  useEffect(() => {
    if (wasLost.current && !lost) void load()
    wasLost.current = lost
  }, [lost, load])
  // One action at a time. The flag is a ref so two clicks before a render cannot both run; buttons stay focusable (aria-disabled).
  const run = async (action: () => Promise<Failure | null>) => {
    if (working.current) return
    working.current = true
    setBusy(true)
    setFailure(null)
    setDetail({})
    const failed = await action()
    working.current = false
    if (!alive.current) return
    setFailure(failed)
    setBusy(false)
  }
  const act = actions({ load, show, hasList: () => current.current !== null, setItems: (u) => setItems((all) => u(all ?? [])), setNotice, setDetail })
  return { items, notice, loadFailed, busy, failure, detail, add: () => void run(act.add), remove: (id) => void run(() => act.remove(id)), check: () => void run(act.check), reload: () => void load() }
}

export function RepositoriesGroup({ ring, onRingEnd, lost = false }: { ring: number | null; onRingEnd: () => void; lost?: boolean }) {
  const { t } = useI18n()
  const repos = useRepositories(lost)
  const { items, busy } = repos
  return (
    <Group id="repositories" title={t('settings.nav.repositories')} description={t('settings.repositories.desc')} ring={ring} onRingEnd={onRingEnd} footer={<Footer repos={repos} />} testId="settings-repositories">
      {repos.loadFailed && (
        <div className="st-row">
          <p className="err" role="alert" data-testid="repositories-load-failed">
            {t('settings.repositories.loadFailed')}
          </p>
          <Button size="sm" onClick={repos.reload} data-testid="repositories-reload">
            {t('state.retry')}
          </Button>
        </div>
      )}
      {!repos.loadFailed && items === null && (
        <div className="st-row">
          <p className="mu" role="status" data-testid="repositories-loading">
            {t('common.loading')}
          </p>
        </div>
      )}
      {items?.length === 0 && (
        <div className="st-row">
          <p className="mu" data-testid="repositories-empty">
            {t('settings.repositories.empty')}
          </p>
        </div>
      )}
      {items?.map((entry) => <RepositoryRow key={entry.id} entry={entry} busy={busy} onRemove={repos.remove} />)}
    </Group>
  )
}

function RepositoryRow({ entry, busy, onRemove }: { entry: RepositoryEntry; busy: boolean; onRemove: (id: string) => void }) {
  const { t } = useI18n()
  const status: RepositoryStatus = known(entry.status) ? entry.status : 'unknown'
  const look = LOOK[status]
  const label = shortLabel(entry.label)
  return (
    <Row
      title={<span title={entry.label}>{label}</span>}
      hint={entry.path}
      hintMono
      warning={status === 'ready' ? undefined : <Refusal status={status} detail={entry} />}
      testId={`repository-${entry.id}`}
    >
      <span className={`st-pl ${look.pill}`} data-testid="repository-status" data-status={status}>
        <span aria-hidden="true">{look.glyph}</span>
        {t(STATUS_WORD[status])}
      </span>
      <Button size="sm" onClick={() => !busy && onRemove(entry.id)} aria-disabled={busy || undefined} aria-label={t('settings.repositories.removeLabel', { label })} data-testid="repository-remove">
        {t('settings.repositories.remove')}
      </Button>
    </Row>
  )
}

// The remedy of a status; for not_repository_root it names the root folder when the engine gave its name.
function remedyOf(t: ReturnType<typeof useI18n>['t'], status: RepositoryStatus, detail: RepositoryRefusalDetail): string {
  if (status === 'ready') return ''
  if (status === 'not_repository_root' && detail.rootLabel) return t('settings.repositories.remedy.not_repository_root_named', { root: shortLabel(detail.rootLabel) })
  return t(REMEDY[status])
}

/** The engine's refusal message as received, as text; nothing when it sent none. */
function EngineMessage({ message }: { message?: string }) {
  const { t } = useI18n()
  if (!message) return null
  return (
    <span data-testid="repository-engine-message">
      {' '}
      {t('settings.repositories.engineMessage', { message })}
    </span>
  )
}

/** A status's remedy and, when the engine sent one, its message as received, as text. */
function Refusal({ status, detail }: { status: RepositoryStatus; detail: RepositoryRefusalDetail }) {
  const { t } = useI18n()
  return (
    <>
      {remedyOf(t, status, detail)}
      <EngineMessage message={detail.message} />
    </>
  )
}

function FailureText({ failure, detail }: { failure: Failure; detail: RepositoryRefusalDetail }) {
  const { t } = useI18n()
  if (failure in FAILURE_KEY) return <>{t(FAILURE_KEY[failure as keyof typeof FAILURE_KEY])}</>
  // A typed folder status from the engine: not added, with its status word and remedy.
  const status: RepositoryStatus = known(failure) ? failure : 'unknown'
  const refused = t('settings.repositories.add.refused', { status: t(STATUS_WORD[status]), remedy: remedyOf(t, status, detail) })
  return (
    <>
      {refused}
      <EngineMessage message={detail.message} />
    </>
  )
}

function Footer({ repos }: { repos: Repositories }) {
  const { t } = useI18n()
  const { busy, items } = repos
  return (
    <div className="st-foot" data-testid="repositories-actions">
      {repos.notice && (
        <p className="st-card-state bad" role="status" data-testid="repositories-reset">
          {t('settings.repositories.notice.reset')}
        </p>
      )}
      {repos.failure && (
        <p className="err" role="alert" data-testid="repositories-failure" data-failure={repos.failure}>
          <FailureText failure={repos.failure} detail={repos.detail} />
        </p>
      )}
      <div className="st-actions">
        <Button size="sm" onClick={repos.add} aria-disabled={busy || undefined} data-testid="repositories-add">
          {t('settings.repositories.add')}
        </Button>
        <Button size="sm" onClick={() => items !== null && repos.check()} aria-disabled={busy || items === null || undefined} data-testid="repositories-check">
          {t('settings.repositories.check')}
        </Button>
      </div>
    </div>
  )
}
