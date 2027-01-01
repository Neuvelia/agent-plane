import { useI18n } from '../i18n'
import type { NodeView } from '../reducer'
import type { GraphSummary } from '../types'
import { nodeUsage, reported, type CallUsage, type UsageCall } from '../usage'
import { useUsageWords } from '../usageView'
import { Section } from './parts'

// The usage of an attempt and of a step in the run inspector (F3.10a). Neither
// section is there until something was reported (#758 D1); then what is missing
// reads as unknown.

/** A total is marked incomplete only when it shows a number or says why it has none. */
function Incomplete({ show }: { show: boolean }) {
  const { t } = useI18n()
  return show ? <span className="ri-tag mu">{t('usage.incomplete')}</span> : null
}

function Row({ label, value, incomplete = false, testId }: { label: string; value: string; incomplete?: boolean; testId: string }) {
  return (
    <div className="ri-row" data-testid={testId}>
      <span className="mu">{label}</span>
      <span className="v mono">{value}</span>
      <Incomplete show={incomplete} />
    </div>
  )
}

/** The usage of one attempt of a loop; absent when the attempt reported none. */
export function AttemptUsage({ usage }: { usage: CallUsage | undefined }) {
  const { t, tokens, cost } = useUsageWords()
  if (!reported(usage)) return null
  return (
    <Section title={t('usage.title')} testId="ri-usage">
      <div className="ri-card">
        <Row label={t('usage.input')} value={tokens(usage.inputTokens)} testId="usage-input" />
        <Row label={t('usage.output')} value={tokens(usage.outputTokens)} testId="usage-output" />
        <Row label={t('usage.cost')} value={cost(usage)} testId="usage-cost" />
      </div>
      <p className="ri-p small mu">{t('usage.note')}</p>
    </Section>
  )
}

/** The totals of a node and, with more than one call, each call. Absent when no call of the node reported any. */
export function NodeUsageSection({ node, graph }: { node: NodeView; graph: GraphSummary | null }) {
  const { t, tokens, cost, costTotal } = useUsageWords()
  const usage = nodeUsage(node, graph)
  if (!usage?.calls.some((c) => reported(c.usage))) return null
  const { input, output, cost: total } = usage
  const callName = (c: UsageCall) => `${c.number === undefined ? t('usage.call') : t('usage.attempt', { n: c.number })}${c.earlier ? ` (${t('usage.beforeResume')})` : ''}`
  const notes = [t('usage.note'), (input.incomplete || output.incomplete || total.incomplete) && t('usage.noteIncomplete'), total.notAdded && t('usage.noteNotAdded')].filter(Boolean)
  return (
    <Section title={t('usage.title')} testId="ri-usage">
      <div className="ri-card">
        <Row label={t('usage.input')} value={tokens(input.total)} incomplete={input.total !== undefined && input.incomplete} testId="usage-input" />
        <Row label={t('usage.output')} value={tokens(output.total)} incomplete={output.total !== undefined && output.incomplete} testId="usage-output" />
        <Row label={t('usage.cost')} value={costTotal(total)} incomplete={(total.total !== undefined || total.notAdded) && total.incomplete} testId="usage-cost" />
        {usage.calls.length > 1 &&
          usage.calls.map((c) => (
            <Row key={c.key} label={callName(c)} value={t('usage.callSummary', { input: tokens(c.usage.inputTokens), output: tokens(c.usage.outputTokens), cost: cost(c.usage) })} testId="usage-call" />
          ))}
      </div>
      <p className="ri-p small mu">{notes.join(' ')}</p>
    </Section>
  )
}
