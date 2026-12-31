import { useI18n } from '../i18n'
import appIcon from '../../build/icons/256x256.png'
import { TechText } from './techText'
import '../startup.css'

/** The whole window while the engine connects: the app icon over the animated wordmark (F2.5a, presentation only). */
export function StartupLoader({ leaving }: { leaving: boolean }) {
  const { t } = useI18n()
  const still = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches
  return (
    <div className={`startup${leaving ? ' leaving' : ''}`} role="status" aria-label={t('startup.loading')} data-testid="startup-loader">
      <div className="startup-body">
        <img className="startup-icon" src={appIcon} alt="" width={84} height={84} draggable={false} />
        <TechText text="Tarmind" animate={!still && !leaving} />
      </div>
    </div>
  )
}
