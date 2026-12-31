import { useMemo, useState } from 'react'
import { listApprovals, listRuns } from './api'
import { useConnectionReport } from './connection'
import { EngineErrorState, LoadingState } from './states'
import { usePoll } from './hooks'
import { formatDateTime } from './i18n'
import { useI18n } from './i18n'
import { ApprovalBox } from './approvalBox'
import { readBlastRadius } from './blastRadius'
import { formatDuration } from './insight'
import { filterRuns, groupRuns, NO_REPO, repoLabels, repoOf, runDurationMs, shortVersion, sortedUnique, sourceLabel, type RunFilter, type RunGroupBy } from './runsFilter'
import { RunPill } from './status'
import { Button, Card, Field, HelpTip, ListRow, Pill, SegmentedControl } from './ui/primitives'

// Runs list and Approvals on the design system. The run inspector lives in
// inspector/ (F2.5g), New run in NewRun.tsx (F2.5e).

export interface RunsSelection {
  filter: RunFilter
  groupBy: RunGroupBy
}

export function RunsList({ onOpen, selection, onChange }: { onOpen: (id: string, selection: RunsSelection) => void; selection?: RunsSelection; onChange?: (selection: RunsSelection) => void }) {
  const { t } = useI18n()
  const { data: runs, status, retry } = usePoll(listRuns, 1500)
  const [local, setLocal] = useState<RunsSelection>({ filter: { repo: '', graph: '' }, groupBy: 'none' })
  const { filter, groupBy } = selection ?? local
  const change = onChange ?? setLocal
  const setFilter = (filter: RunFilter) => change({ filter, groupBy })
  const setGroupBy = (groupBy: RunGroupBy) => change({ filter, groupBy })
  useConnectionReport('runs', status === 'error')
  const shown = useMemo(() => filterRuns(runs ?? [], filter), [runs, filter])
  const labels = useMemo(() => repoLabels(runs ?? []), [runs])
  const repoLabel = (key: string) => (key === NO_REPO ? t('runs.noRepo') : (labels.get(key) ?? key))
  const repos = useMemo(() => [...new Set((runs ?? []).map(repoOf))].sort((a, b) => repoLabel(a).localeCompare(repoLabel(b))), [runs, labels])
  const graphs = useMemo(() => sortedUnique((runs ?? []).map((r) => r.graph_id)), [runs])
  const groupLabel = (key: string) => (groupBy === 'repo' ? repoLabel(key) : key)
  return (
    <section className="list-page">
      <h1>{t('runs.title')}</h1>
      {status === 'error' ? (
        <EngineErrorState onRetry={retry} />
      ) : !runs ? (
        <LoadingState />
      ) : runs.length === 0 ? (
        <div className="empty-state" data-testid="no-runs">
          {t('runs.empty')}
        </div>
      ) : (
        <>
          <div className="runs-filters" data-testid="runs-filters">
            <Field label={t('runs.filter.repo')} htmlFor="runs-filter-repo">
              <select id="runs-filter-repo" className="input" value={filter.repo} onChange={(e) => setFilter({ ...filter, repo: e.target.value })} data-testid="runs-filter-repo">
                <option value="">{t('runs.filter.all')}</option>
                {filter.repo && !repos.includes(filter.repo) && <option value={filter.repo}>{t('runs.filter.unavailable')}</option>}
                {repos.map((r) => (
                  <option key={r} value={r}>
                    {repoLabel(r)}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={t('runs.filter.graph')} htmlFor="runs-filter-graph">
              <select id="runs-filter-graph" className="input" value={filter.graph} onChange={(e) => setFilter({ ...filter, graph: e.target.value })} data-testid="runs-filter-graph">
                <option value="">{t('runs.filter.all')}</option>
                {filter.graph && !graphs.includes(filter.graph) && <option value={filter.graph}>{filter.graph}</option>}
                {graphs.map((g) => (
                  <option key={g} value={g}>
                    {g}
                  </option>
                ))}
              </select>
            </Field>
            <div className="field runs-group">
              <span className="lb">{t('runs.groupBy')}</span>
              <SegmentedControl
                label={t('runs.groupBy')}
                value={groupBy}
                onChange={setGroupBy}
                segments={(['none', 'repo', 'graph'] as const).map((g) => ({ value: g, label: t(`runs.group.${g}`), testId: `runs-group-${g}` }))}
              />
            </div>
          </div>
          {shown.length === 0 ? (
            <div className="empty-state" data-testid="runs-no-match">
              {t('runs.noMatch')}
            </div>
          ) : (
            <table className="runs" data-testid="runs-table">
              <thead>
                <tr>
                  <th>{t('runs.col.status')}</th>
                  <th>{t('runs.col.graph')}</th>
                  <th>{t('runs.col.version')}</th>
                  <th>{t('runs.col.source')}</th>
                  <th>{t('runs.col.started')}</th>
                  <th>{t('runs.col.duration')}</th>
                  <th>{t('runs.col.events')}</th>
                  <th>{t('runs.col.run')}</th>
                </tr>
              </thead>
              {groupRuns(shown, groupBy).map((g) => (
                <tbody key={g.key} data-testid={groupBy === 'none' ? undefined : 'run-group'}>
                  {groupBy !== 'none' && (
                    <tr className="run-group-head">
                      <th colSpan={8} scope="colgroup">
                        {groupLabel(g.key)} <span className="mu mono">({g.runs.length})</span>
                      </th>
                    </tr>
                  )}
                  {g.runs.map((r) => {
                    const ms = runDurationMs(r)
                    const source = sourceLabel(r)
                    return (
                      <tr key={r.run_id} data-testid="run-row">
                        <td>
                          <RunPill status={r.status} />
                        </td>
                        {/* A real button; its ::after stretches over the row so the whole row is clickable. */}
                        <td>
                          <button type="button" className="row-link" onClick={() => onOpen(r.run_id, { filter, groupBy })} data-testid="run-open">
                            {r.graph_id}
                          </button>
                        </td>
                        <td className="mono mu" title={r.graph_version} data-testid="run-graph-version">
                          {shortVersion(r.graph_version) ?? '—'}
                        </td>
                        <td className="mono" title={r.runtime_version ? `${r.repo_commit ?? ''} · v${r.runtime_version}` : r.repo_commit} data-testid="run-source">
                          {source ?? '—'}
                        </td>
                        <td className="mono">{formatDateTime(r.started_at)}</td>
                        <td className="mono" data-testid="run-duration">
                          {ms === undefined ? '—' : formatDuration(ms)}
                        </td>
                        <td className="mono">{r.event_count}</td>
                        <td className="mono mu">{r.run_id.slice(0, 8)}</td>
                      </tr>
                    )
                  })}
                </tbody>
              ))}
            </table>
          )}
        </>
      )}
    </section>
  )
}

export function Approvals({ onOpen, initialSelected }: { onOpen: (runId: string, selected: string) => void; initialSelected?: string }) {
  const { t } = useI18n()
  const { data: approvals, status, retry } = usePoll(listApprovals, 1000)
  const [chosen, setChosen] = useState<string | null>(initialSelected ?? null)
  useConnectionReport('approvals', status === 'error')
  if (status === 'error' || !approvals || approvals.length === 0)
    return (
      <section className="list-page">
        <h1>{t('approvals.title')}</h1>
        {status === 'error' ? (
          <EngineErrorState onRetry={retry} />
        ) : !approvals ? (
          <LoadingState />
        ) : (
          <div className="empty-state" data-testid="no-approvals">
            {t('approvals.empty')}
          </div>
        )}
      </section>
    )
  // Unless the person picked one that is still pending, show the first.
  const current = approvals.find((a) => a.node_run_id === chosen) ?? approvals[0]!
  return (
    <section className="list-page">
      <h1>{t('approvals.title')}</h1>
      <div className="approvals-grid">
        <Card title={t('approvals.inbox')} subtitle={t('approvals.pendingCount', { count: approvals.length })} action={<HelpTip>{t('approvals.inboxHelp')}</HelpTip>} testId="approvals-inbox">
          {approvals.map((a) => (
            <ListRow key={a.node_run_id} selected={a.node_run_id === current.node_run_id} onClick={() => setChosen(a.node_run_id)} testId="approval-row">
              <Pill tone="w" small>{t('status.approval.pending')}</Pill>
              <span style={{ flex: 1 }}>{a.node_id}</span>
              <span className="mono mu">{a.run_id.slice(0, 8)}</span>
            </ListRow>
          ))}
        </Card>
        <Card
          key={current.node_run_id}
          title={current.node_id}
          subtitle={t('approvals.run', { id: current.run_id.slice(0, 8) })}
          action={<Button size="sm" onClick={() => onOpen(current.run_id, current.node_run_id)}>{t('approval.openRun')}</Button>}
          testId="approval-card"
        >
          <ApprovalBox runId={current.run_id} nodeRunId={current.node_run_id} prompt={current.prompt} context={current.context} blastRadius={readBlastRadius(current.blast_radius)} />
        </Card>
      </div>
    </section>
  )
}
