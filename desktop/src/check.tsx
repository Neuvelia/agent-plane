import type { CheckView } from './reducer'
import { Breakable, BreakPoint } from './ui/breakable'

/** The recorded evidence items of one check, as the engine recorded them (Compare, F2.8a). A value may start on the line after its `name=`. */
export function EvidenceList({ check }: { check: CheckView }) {
  return (
    <>
      {check.evidence.map((e, i) => (
        <div className="evidence mono" key={i} data-testid="check-evidence">
          <span className="mu"><Breakable text={e.source} /></span>
          {e.path && <span> path=<BreakPoint /><Breakable text={e.path} /></span>}
          {e.exitCode !== undefined && <span> exit={e.exitCode}</span>}
          {e.stdout && <pre><Breakable text={e.stdout} /></pre>}
          {e.stderr && <pre><Breakable text={e.stderr} /></pre>}
          {e.omitted ? <span className="mu"> +{e.omitted} omitted</span> : null}
          {e.reference && (
            <span className="mu">
              {' '}
              <Breakable text={`${e.reference.kind}=`} />
              <BreakPoint />
              <Breakable text={`${e.reference.state}${e.reference.reason ? ` (${e.reference.reason})` : ''}`} />
            </span>
          )}
        </div>
      ))}
    </>
  )
}
