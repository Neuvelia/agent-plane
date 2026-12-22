import { agentRepoRows, agentWorkspace, pendingChanges, type AgentRepoRow, type PendingChange } from './newRunModel'
import { useI18n } from './i18n/context'
import { CheckRow } from './newRunCheckRow'
import { STATUS_WORD } from './settings/repositories'
import type { useNewRun } from './useNewRun'
import type { RepositoryEntry } from './types'

// F2.13 slice D3 (requirement 12): the workspace of each Agent node against the repository
// list, "Use a repository from your list", and the pending change with an explicit
// "Save to graph file". Picking changes nothing on disk and nothing in the open document.
// F2.14 requirement 9: an empty or unlisted workspace blocks Start, so its row reads as a
// failed check and Run points at the first one (`blockingRowId`).

type Screen = ReturnType<typeof useNewRun>

function Picker({ row, options, s }: { row: AgentRepoRow; options: RepositoryEntry[]; s: Screen }) {
  const { t } = useI18n()
  return (
    <select aria-label={t('newrun.repo.pickFor', { node: row.node })} value={s.pending[row.node] ?? ''} disabled={s.saving} data-testid={`repo-pick-${row.node}`} onChange={(e) => e.target.value !== '' && s.pickRepository(row.node, e.target.value)}>
      <option value="">{t('newrun.repo.pick')}</option>
      {options.map((r) => (
        <option key={r.id} value={r.path} disabled={r.status !== 'ready'}>
          {r.status === 'ready' ? r.label : t('newrun.repo.optionNotReady', { label: r.label, status: t(STATUS_WORD[r.status] ?? STATUS_WORD.unknown) })}
        </option>
      ))}
    </select>
  )
}

function RepoRow({ row, options, s }: { row: AgentRepoRow; options: RepositoryEntry[]; s: Screen }) {
  const { t } = useI18n()
  if (row.listed) {
    const label = row.listed.status === 'ready' ? row.listed.label : t('newrun.repo.optionNotReady', { label: row.listed.label, status: t(STATUS_WORD[row.listed.status] ?? STATUS_WORD.unknown) })
    return <CheckRow tone="idle" title={t('newrun.repo.listed', { node: row.node, label })} testId={`repo-row-${row.node}`} />
  }
  const detail = (
    <>
      {row.workspace === '' ? t('newrun.repo.empty') : <span className="mono">{row.workspace}</span>}{' '}
      {options.length > 0 ? <Picker row={row} options={options} s={s} /> : <span>{t('newrun.repo.none')}</span>}
    </>
  )
  return <CheckRow tone="bad" id={unlistedRowId(row.node)} title={t('newrun.repo.notListed', { node: row.node })} detail={detail} testId={`repo-row-${row.node}`} />
}

function ProblemText({ s }: { s: Screen }) {
  const { t } = useI18n()
  const p = s.saveProblem
  if (!p) return null
  const text = p.kind === 'conflict' ? t('newrun.repo.conflict') : p.kind === 'gone' ? t('newrun.repo.gone') : (p.message === '' ? t('newrun.repo.saveFailedPlain') : t('newrun.repo.saveFailed', { message: p.message }))
  return (
    <span className="nr-err" role="alert" data-testid="repo-problem" data-kind={p.kind}>
      {text}
    </span>
  )
}

function PendingBlock({ changes, s }: { changes: PendingChange[]; s: Screen }) {
  const { t } = useI18n()
  return (
    <li className="nr-chk" id="nr-repo-pending" data-tone="warn" data-testid="repo-pending">
      <div>
        <b>{t('newrun.repo.pending')}</b>
        {changes.map((c) => (
          <span className="nr-chk-d mono" key={c.node} data-testid="repo-change">
            {t('newrun.repo.change', { node: c.node, from: c.from === '' ? t('newrun.repo.emptyValue') : c.from, to: c.to })}
          </span>
        ))}
        <ProblemText s={s} />
        <span className="nr-chk-d">
          <button type="button" className="ib-btn pr" data-testid="repo-save" disabled={s.saving} onClick={s.savePending}>
            {t(s.saving ? 'newrun.repo.saving' : 'newrun.repo.save')}
          </button>{' '}
          <button type="button" className="ib-btn" data-testid="repo-cancel" disabled={s.saving} onClick={s.cancelPending}>
            {t('newrun.repo.cancel')}
          </button>
        </span>
      </div>
    </li>
  )
}

const unlistedRowId = (node: string) => `nr-repo-row-${node}`
const UNREAD_ROW_ID = 'nr-repo-unread'

/** The id of the row that says why Start is blocked: the list not read yet, else the first unlisted node. */
export const blockingRowId = (unlisted: readonly string[], listRead: boolean): string | undefined => (unlisted.length === 0 ? undefined : listRead ? unlistedRowId(unlisted[0]!) : UNREAD_ROW_ID)

/** Rows for the preflight list: one per Agent node, then the pending change when there is one. */
export function RepositoryRows({ s }: { s: Screen }) {
  const { t } = useI18n()
  if (!s.def || s.validating) return null
  // Until the list has been read once there is nothing to name or offer, and nothing can be picked; an Agent graph waits for it.
  if (s.repositories === null) return agentWorkspace(s.def).agents > 0 ? <CheckRow tone="pending" id={UNREAD_ROW_ID} title={t('newrun.repo.unread')} testId="repo-unread" /> : null
  const repos = s.repositories
  const rows = agentRepoRows(s.def, repos)
  const changes = pendingChanges(rows, s.pending)
  return (
    <>
      {rows.map((r) => (
        <RepoRow key={r.node} row={r} options={repos} s={s} />
      ))}
      {changes.length > 0 && <PendingBlock changes={changes} s={s} />}
    </>
  )
}
