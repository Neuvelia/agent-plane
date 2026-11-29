import { scopeOf } from './compare'
import { useI18n } from './i18n/context'
import type { CheckView } from './reducer'
import { VerdictPill } from './status'
import { KeyValue, Tag } from './ui/primitives'

/** One check result as the engine recorded it: verdict, ID, kind, duration, reason and evidence. */
export function CheckResultView({ check }: { check: CheckView }) {
  return (
    <div className="check" data-testid="check-result">
      <div className="row">
        <VerdictPill verdict={check.verdict} />
        <span className="mono">{check.checkId}</span>
        <Tag>{check.kind}</Tag>
        <span className="mu mono">{check.durationMs} ms</span>
      </div>
      <div className="reason" data-testid="check-reason">
        {check.reason}
      </div>
      <EvidenceList check={check} />
      <CheckScope check={check} />
    </div>
  )
}

/** F2.7 FR3: what the check read and, for changed_files_scope, the policy and observation it judged. */
export function CheckScope({ check }: { check: CheckView }) {
  const { t } = useI18n()
  const rows = []
  if (check.checkedInputs.length > 0) rows.push({ name: t('check.checkedInputs'), value: <span data-testid="check-inputs">{check.checkedInputs.join(', ')}</span> })
  const c = check.changedFilesScope
  if (c) {
    const allowed = c.scopeRedacted ? t('check.allowedRedacted') : c.allowedPaths.length ? c.allowedPaths.join(', ') : t('check.noAllowedPaths')
    rows.push({ name: t('check.scopeMode'), value: <span data-testid="check-scope-mode">{c.mode}</span> })
    // A check that could not inspect Git records observed_count 0: that is unknown, not zero files.
    const observed = scopeOf(check).kind === 'indeterminate' ? t('check.notDetermined') : String(c.observedCount)
    rows.push({ name: t('check.observedCount'), value: <span data-testid="check-observed-count">{observed}</span> })
    rows.push({ name: t('check.allowedPaths'), value: <span data-testid="check-allowed-paths">{allowed}</span> })
  }
  if (rows.length === 0) return null
  return (
    <div data-testid="check-scope">
      <KeyValue rows={rows} />
    </div>
  )
}

export function EvidenceList({ check }: { check: CheckView }) {
  return (
    <>
      {check.evidence.map((e, i) => (
        <div className="evidence mono" key={i} data-testid="check-evidence">
          <span className="mu">{e.source}</span>
          {e.path && <span> path={e.path}</span>}
          {e.exitCode !== undefined && <span> exit={e.exitCode}</span>}
          {e.stdout && <pre>{e.stdout}</pre>}
          {e.stderr && <pre>{e.stderr}</pre>}
          {e.omitted ? <span className="mu"> +{e.omitted} omitted</span> : null}
          {e.reference && (
            <span className="mu">
              {' '}
              {e.reference.kind}={e.reference.state}
              {e.reference.reason ? ` (${e.reference.reason})` : ''}
            </span>
          )}
        </div>
      ))}
    </>
  )
}
