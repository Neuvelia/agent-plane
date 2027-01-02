import { useI18n } from './i18n'
import type { MessageKey } from './i18n'
import { Pill, type Tone } from './ui/primitives'
import type { CheckView, NodeStatus, RunStatus } from './reducer'
import { unfinishedSearch } from './secretSearch'

export { Pill }

const NODE: Record<NodeStatus, [MessageKey, Tone]> = {
  pending: ['status.node.pending', 'n'],
  ready: ['status.node.ready', 'n'],
  running: ['status.node.running', 'b'],
  retrying: ['status.node.retrying', 'b'],
  waiting_human: ['status.node.waiting_human', 'w'],
  succeeded: ['status.node.succeeded', 'p'],
  failed: ['status.node.failed', 'x'],
  skipped: ['status.node.skipped', 'n'],
  cancelled: ['status.node.cancelled', 'n'],
  interrupted: ['status.node.interrupted', 'n'],
}
// The store also reports runs this build cannot read: "unsupported" (a newer event schema).
const RUN: Record<RunStatus | 'unsupported', [MessageKey, Tone]> = {
  running: ['status.run.running', 'b'],
  succeeded: ['status.run.succeeded', 'p'],
  failed: ['status.run.failed', 'x'],
  cancelled: ['status.run.cancelled', 'n'],
  interrupted: ['status.run.interrupted', 'n'],
  unsupported: ['status.run.unsupported', 'x'],
}
/** The catalogue key for a run status as the store reports it; undefined for a status this build does not know. */
export function runStatusKey(status: string): MessageKey | undefined {
  return Object.hasOwn(RUN, status) ? RUN[status as RunStatus | 'unsupported'][0] : undefined
}
const GATE: Record<string, [MessageKey, Tone]> = {
  green: ['status.gate.green', 'p'],
  red: ['status.gate.red', 'x'],
}

export function NodePill({ status, label }: { status: NodeStatus; label?: string }) {
  const { t } = useI18n()
  const [key, tone] = NODE[status]
  return (
    <Pill tone={tone} testId="node-status">
      {label ?? t(key)}
    </Pill>
  )
}

export function RunPill({ status }: { status: string }) {
  const { t } = useI18n()
  const known = RUN[status as RunStatus | 'unsupported']
  return (
    <Pill tone={known ? known[1] : 'n'} testId="run-status">
      {known ? t(known[0]) : status}
    </Pill>
  )
}

export function VerdictPill({ check }: { check: CheckView }) {
  const { t } = useI18n()
  const search = unfinishedSearch(check)
  if (search) return <Pill tone="n">{t(search)}</Pill>
  const [key, tone] = GATE[check.verdict] ?? (['status.gate.unknown', 'n'] as [MessageKey, Tone])
  return <Pill tone={tone}>{t(key)}</Pill>
}

/** A human gate's decision (machine values "approved" / "rejected") or its pending state. */
export function ApprovalPill({ decision }: { decision?: string }) {
  const { t } = useI18n()
  if (decision === 'approved') return <Pill tone="p">{t('status.approval.approved')}</Pill>
  if (decision === 'rejected') return <Pill tone="x">{t('status.approval.rejected')}</Pill>
  return <Pill tone="w">{t('status.approval.pending')}</Pill>
}

/**
 * The text of an attempt outcome, the same in the pill and in the attempt tabs:
 * the engine's machine value shown literally, or "in
 * progress" while the attempt has none. `interrupted` is derived for an
 * unfinished attempt of a run that is no longer running (F3.2).
 */
function outcomeText(outcome: string | undefined, t: (key: MessageKey) => string): string {
  return outcome ? outcome.replaceAll('_', ' ') : t('status.inProgress')
}

export function OutcomePill({ outcome }: { outcome?: string }) {
  const { t } = useI18n()
  if (!outcome) return <Pill tone="b">{outcomeText(outcome, t)}</Pill>
  // A rejected or timed-out attempt is retried within the loop budget: a warning, not an error.
  const tone: Tone = outcome === 'accepted' ? 'p' : outcome === 'rejected' || outcome === 'timeout' ? 'w' : outcome === 'cancelled' || outcome === 'interrupted' ? 'n' : 'x'
  return <Pill tone={tone}>{outcomeText(outcome, t)}</Pill>
}
