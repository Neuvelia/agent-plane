import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { Icon } from '../src/ui/icons'
import { Glyph } from '../src/ui/glyphs'

it('[F2.5j-AC3] keeps PixilUI navigation decorative and honors reduced motion', () => {
  const html = renderToStaticMarkup(<Icon name="inbox" size={21} />)
  expect(html).toContain('prefers-reduced-motion:no-preference')
  expect(html).toContain('width="21"')
  expect(html).toContain('aria-hidden="true"')
  expect(html).toContain('focusable="false"')
})

it('distinguishes run states without relying on color', () => {
  const states = ['ok', 'bad', 'warn', 'paused', 'approval', 'running', 'idle'] as const
  const shapes = states.map(kind => renderToStaticMarkup(<Glyph kind={kind} />).match(/<svg.*?class="pxi (pxi-[\w-]+)/)![1])
  expect(new Set(shapes).size).toBe(states.length)
})
