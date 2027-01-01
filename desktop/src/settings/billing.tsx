import { useId, useState } from 'react'
import { useI18n } from '../i18n'
import type { BillingProvider } from '../types'
import { Icon } from '../ui/icons'
import { Button } from '../ui/primitives'
import { Row } from './parts'

/** The providers of main's table (`electron/billing.cjs`), by their own names. No address is known here. */
export const BILLING_PROVIDERS: readonly { id: BillingProvider; name: string }[] = [
  { id: 'anthropic', name: 'Anthropic' },
  { id: 'openai', name: 'OpenAI' },
  { id: 'gemini', name: 'Gemini' },
  { id: 'xai', name: 'xAI' },
  { id: 'openrouter', name: 'OpenRouter' },
  { id: 'deepseek', name: 'DeepSeek' },
]

/** Links to the providers' billing pages (F3.10b, ADR-0108): a click asks main to open the system browser. */
export function BillingLinks() {
  const { t } = useI18n()
  const xaiHintId = useId()
  const [failed, setFailed] = useState<BillingProvider | null>(null)
  const open = async (provider: BillingProvider) => {
    setFailed(null)
    const opened = await window.tarmind.openBillingPage(provider).catch(() => false)
    if (!opened) setFailed(provider)
  }
  return (
    <section className="st-billing" aria-labelledby="st-billing-h" data-testid="settings-billing">
      <h2 id="st-billing-h">{t('settings.billing.title')}</h2>
      <p className="st-desc">{t('settings.billing.desc')}</p>
      <div className="st-list">
        {BILLING_PROVIDERS.map(({ id, name }) => (
          <Row key={id} title={name} hint={id === 'xai' ? t('settings.billing.xaiHint') : undefined} hintId={id === 'xai' ? xaiHintId : undefined}>
            {failed === id && (
              <span className="st-notice err" role="alert" data-testid={`billing-failed-${id}`}>
                {t('settings.billing.failed')}
              </span>
            )}
            <Button size="sm" onClick={() => void open(id)} aria-label={id === 'xai' ? t('settings.billing.openXai') : t('settings.billing.openFor', { provider: name })} aria-describedby={id === 'xai' ? xaiHintId : undefined} data-testid={`billing-open-${id}`}>
              {t('settings.billing.open')}
              <Icon name="reveal" size={14} />
            </Button>
          </Row>
        ))}
      </div>
    </section>
  )
}
