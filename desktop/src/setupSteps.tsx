import { useId, type CSSProperties, type RefObject } from 'react'
import { useI18n, type LocaleChoice } from './i18n/context'
import type { MessageKey } from './i18n'
import { RepositoryChoice, type RepositoryChoiceState } from './editor/RepositoryChoice'
import { useProfileNameField } from './profileName'
import { SETUP_GRAPH_TEXT, SETUP_STEPS, BLANK, type SetupCard } from './setup'
import { NodeGlyph } from './setupIcons'

// Steps 1 and 3 of setup (step 2 is setupAgentsStep.tsx). Each is a headline,
// one picture and, at most, one quiet action; the footer owns the primary.

type HeadRef = RefObject<HTMLHeadingElement | null>
const delay = (s: number): CSSProperties => ({ animationDelay: `${s}s` })

export function StepHead({ n, title, sub, headRef }: { n: number; title: string; sub?: string; headRef: HeadRef }) {
  const { t } = useI18n()
  return (
    <div className="su-a">
      <div className="su-eye" aria-hidden="true">
        {t('setup.eyebrow', { n, total: SETUP_STEPS.length })}
      </div>
      <h2 className="su-h" ref={headRef} tabIndex={-1} data-testid="setup-heading">
        {title}
      </h2>
      {sub && <p className="su-sub">{sub}</p>}
    </div>
  )
}

/** The header's language switch: the profile menu is hidden during setup. Language names are never translated. */
export function LanguageSwitch() {
  const { t, locale, setChoice } = useI18n()
  const names: [Exclude<LocaleChoice, 'system'>, string][] = [['en', 'English'], ['pl', 'Polski']]
  return (
    <div className="su-lang" role="group" aria-label={t('setup.language')}>
      {names.map(([id, name]) => (
        <button key={id} type="button" lang={id} aria-pressed={locale === id} onClick={() => setChoice(id)} data-testid={`setup-lang-${id}`}>
          {name}
        </button>
      ))}
    </div>
  )
}

const EXAMPLE: { kind: string; label: MessageKey; pop: number; glow: number }[] = [
  { kind: 'shell', label: 'setup.example.read', pop: 0.15, glow: 1.75 },
  { kind: 'agent', label: 'setup.example.fix', pop: 0.45, glow: 3.06 },
  { kind: 'gate', label: 'setup.example.tests', pop: 0.75, glow: 4.3 },
  { kind: 'human', label: 'setup.example.approve', pop: 1.05, glow: 5.6 },
]

/** Step 1: four example steps pop in as a graph and a pulse flows through them; then the optional name (F2.5h). */
export function WelcomeStep({ headRef, onNext }: { headRef: HeadRef; onNext: () => void }) {
  const { t } = useI18n()
  return (
    <div className="su-col" data-testid="setup-step-welcome">
      <StepHead n={1} title={t('welcome.title', { app: t('app.name') })} sub={t('setup.welcome.sub')} headRef={headRef} />
      <div className="su-flow" role="img" aria-label={t('setup.welcome.graph')}>
        <span className="su-pulse" aria-hidden="true" />
        {EXAMPLE.map((n, i) => (
          <FlowNode key={n.kind} node={n} first={i === 0} label={t(n.label)} />
        ))}
      </div>
      <p className="su-local su-a" style={delay(1.4)}>
        {t('setup.welcome.local')}
      </p>
      <NameRow onNext={onNext} />
    </div>
  )
}

/**
 * F2.5h: an optional row, not a numbered step. The name is saved as it is typed (the sidebar shows it
 * at once); Leaving it empty is skipping it; Enter goes on to the next step (not while an IME composes).
 */
function NameRow({ onNext }: { onNext: () => void }) {
  const { t } = useI18n()
  const field = useProfileNameField()
  const id = useId()
  const hint = useId()
  return (
    <div className="su-name su-a" style={delay(1.85)} data-testid="setup-name">
      <label htmlFor={id}>{t('setup.name.label')}</label>
      <div className="su-name-row">
        <input
          id={id}
          type="text"
          value={field.text}
          dir="auto"
          placeholder={t('setup.name.field')}
          autoComplete="off"
          spellCheck={false}
          aria-describedby={hint}
          onChange={field.onChange}
          onBlur={field.onBlur}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) onNext()
          }}
          data-testid="setup-name-input"
        />
      </div>
      <p id={hint} className="su-name-hint">
        {t('setup.name.hint')}
      </p>
    </div>
  )
}

function FlowNode({ node, first, label }: { node: (typeof EXAMPLE)[number]; first: boolean; label: string }) {
  const pop = `su-pop .5s var(--su-ease) ${node.pop}s both, su-glow 4.8s ${node.glow}s infinite`
  return (
    <>
      {!first && (
        <div className="su-link" aria-hidden="true">
          <i style={delay(node.pop)} />
        </div>
      )}
      <div className="su-node" style={{ animation: pop }} aria-hidden="true">
        <span className="su-glyph">
          <NodeGlyph kind={node.kind} size={20} />
        </span>
        <b>{label}</b>
      </div>
    </>
  )
}

interface GraphStepProps {
  headRef: HeadRef
  cards: SetupCard[]
  choice: string
  onChoice: (id: string) => void
  onOpen: () => void
  /** The F2.13 repository choice for an agent template; absent: not offered. */
  repository?: RepositoryChoiceState
  /** The agent the agent graph is created with; "" when there is none. */
  agentName: string
}

/** Step 3: cards with a human title and one sentence; only graphs that run here are offered. */
export function GraphStep({ headRef, cards, choice, onChoice, onOpen, repository, agentName }: GraphStepProps) {
  const { t } = useI18n()
  return (
    <div className="su-col" data-testid="setup-step-graph">
      <StepHead n={3} title={t('setup.graph.title')} headRef={headRef} />
      <fieldset className="su-tpls">
        <legend className="sr-only">{t('setup.graph.title')}</legend>
        {cards.map((c, i) => (
          <TemplateCard key={c.id} card={c} on={c.id === choice} at={0.05 + i * 0.05} agentName={agentName} onPick={() => onChoice(c.id)} />
        ))}
      </fieldset>
      {repository && <RepositoryChoice {...repository} />}
      <button type="button" className="su-btn ghost su-a" style={delay(0.1)} onClick={onOpen} data-testid="welcome-open">
        {t('setup.graph.open')}
      </button>
    </div>
  )
}

function TemplateCard({ card, on, at, agentName, onPick }: { card: SetupCard; on: boolean; at: number; agentName: string; onPick: () => void }) {
  const { t } = useI18n()
  const blank = card.id === BLANK
  const text = SETUP_GRAPH_TEXT[card.id]!
  const key = `su-tpl-${card.id}`
  const [nameId, recId, textId, fillId] = ['name', 'rec', 'text', 'fill'].map((part) => `${key}-${part}`) as [string, string, string, string]
  const fill = card.placeholders > 0
  return (
    <label className={`su-tpl su-a${on ? ' on' : ''}`} style={delay(at)} data-testid={`setup-tpl-${card.id}`}>
      <span className="hd">
        <input type="radio" name="setup-template" value={card.id} checked={on} onChange={onPick} aria-labelledby={card.recommended ? `${nameId} ${recId}` : nameId} aria-describedby={fill ? `${textId} ${fillId}` : textId} data-testid={`setup-template-${card.id}`} />
        <span id={nameId} className="nm">{t(text.title)}</span>
        {card.recommended && <span id={recId} className="su-rec">{t('setup.graph.recommended')}</span>}
      </span>
      {/* The picture of the steps is decoration: the sentence below says the same. */}
      <span className="su-path" aria-hidden="true">
        {blank ? (
          <span className="blank" />
        ) : (
          <span className="track">
            {card.flow.map((k, i) => (
              <span key={i} style={{ display: 'contents' }}>
                {i > 0 && <span className="su-seg" />}
                <span className="su-mini">
                  <NodeGlyph kind={k} />
                </span>
              </span>
            ))}
            {on && <span className="pulse" />}
          </span>
        )}
      </span>
      <span className="su-meta" id={textId}>
        {t(text.text, { agent: agentName })}
      </span>
      {fill && (
        <span className="su-needs" id={fillId}>
          {t('setup.graph.folder')}
        </span>
      )}
    </label>
  )
}
