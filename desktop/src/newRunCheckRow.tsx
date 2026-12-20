import type { ReactNode } from 'react'
import type { Tone } from './newRunModel'
import { Glyph, type GlyphKind } from './ui/glyphs'

const TONE_GLYPH: Record<Tone, GlyphKind> = { ok: 'ok', warn: 'warn', bad: 'bad', pending: 'running', idle: 'idle' }

/** One preflight row: a glyph for the tone, a title and an optional one-line detail. */
export function CheckRow({ tone, title, detail, mono, testId, id }: { tone: Tone; title: ReactNode; detail?: ReactNode; mono?: boolean; testId?: string; id?: string }) {
  return (
    <li className="nr-chk" id={id} data-tone={tone} data-testid={testId}>
      <span className="nr-chk-glyph">
        <Glyph kind={TONE_GLYPH[tone]} />
      </span>
      <div>
        <b>{title}</b>
        {detail !== undefined && detail !== '' && <span className={mono ? 'nr-chk-d mono' : 'nr-chk-d'}>{detail}</span>}
      </div>
    </li>
  )
}
