import type { CheckView } from './reducer'

/** The recorded evidence items of one check, as the engine recorded them (Compare, F2.8a). */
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
