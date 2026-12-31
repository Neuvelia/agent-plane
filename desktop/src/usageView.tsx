import { LOCALE, useI18n } from './i18n'
import type { RunView } from './reducer'
import type { GraphSummary } from './types'
import { HelpTip, KPI, Tag } from './ui/primitives'
import { runUsage, type CallUsage, type CostTotal, type TokenTotal } from './usage'

// How usage reads: unknown in words, never 0; a partial total says so (F3.10a).

const count = new Intl.NumberFormat(LOCALE)

export function useUsageWords() {
  const { t } = useI18n()
  const tokens = (n: number | undefined) => (n === undefined ? t('usage.unknown') : count.format(n))
  const amount = (value: string, currency: string | undefined) => (currency ? `${value} ${currency}` : t('usage.noCurrency', { amount: value }))
  const cost = (u: CallUsage) => (u.cost === undefined ? t('usage.unknown') : amount(u.cost, u.currency))
  const costTotal = (c: CostTotal) => (c.notAdded ? t('usage.notAdded') : c.total === undefined ? t('usage.unknown') : amount(c.total, c.currency))
  return { t, tokens, cost, costTotal }
}

/** The two token figures of the run summary; there is no run cost. */
export function RunTokens({ run, graph }: { run: RunView; graph: GraphSummary | null }) {
  const { t, tokens } = useUsageWords()
  const usage = runUsage(run, graph)
  const figure = (label: string, total: TokenTotal | undefined, testId: string) => (
    <span className="kpi-with-tip" data-testid={testId}>
      <KPI label={label} value={usage.kind === 'notApplicable' ? t('kpi.notApplicable') : total?.total === undefined ? undefined : tokens(total.total)} unknownLabel={t('kpi.unknown')} />
      <HelpTip>{t('kpi.tokensHelp')}</HelpTip>
      {total?.total !== undefined && total.incomplete && <Tag>{t('usage.incomplete')}</Tag>}
    </span>
  )
  return (
    <>
      {figure(t('kpi.inputTokens'), usage.kind === 'tokens' ? usage.input : undefined, 'kpi-input-tokens')}
      {figure(t('kpi.outputTokens'), usage.kind === 'tokens' ? usage.output : undefined, 'kpi-output-tokens')}
    </>
  )
}
