import { describe, expect, it } from 'vitest'
import { displayText, visibleParts } from '../src/editor/valueText'
import { withoutCR } from '../src/diffView'

describe('characters that take no space', () => {
  it.each(['\u200B', '\u200C', '\u200D', '\u2060', '\u2061', '\u2062', '\u2063', '\u2064', '\u2065', '\u206A', '\uFEFF', '\u00AD', '\u034F', '\u115F', '\u180E', '\u3164', '\uFE00', '\uFE0E', '\uFE0F', '\uFFA0'])('[F2.10-AC4] marks %j between Latin letters', (c) => {
    const escape = `\\u${c.charCodeAt(0).toString(16).toUpperCase().padStart(4, '0')}`
    expect(displayText(`a${c}b`)).toBe(`a${escape}b`)
  })

  it('[F2.10-AC4] marks a tag character, a surrogate pair, as one escape', () => {
    expect(visibleParts('a\u{E0041}\u{E007F}b')).toEqual([
      { text: 'a', mark: false },
      { text: '\\u{E0041}', mark: true },
      { text: '\\u{E007F}', mark: true },
      { text: 'b', mark: false },
    ])
  })

  it('[F2.10-AC4] marks a supplementary variation selector and one after a plain digit', () => {
    expect(displayText('a\u{E0100}b')).toBe('a\\u{E0100}b')
    expect(displayText('v1\uFE0F.sh')).toBe('v1\\uFE0F.sh')
    expect(displayText('\uFE0Fa')).toBe('\\uFE0Fa')
  })

  it.each([
    ['a keycap', '1\uFE0F\u20E3'],
    ['a symbol in text style', '\u25B6\uFE0E'],
    ['an emoji with a variation selector at the end', 'a \u2764\uFE0F b'],
  ])('keeps the variation selector of %s', (_name, text) => {
    expect(displayText(text)).toBe(text)
  })

  it.each([
    ['an emoji sequence', '\u{1F469}\u200D\u{1F4BB}'],
    ['an emoji with a skin tone', '\u{1F469}\u{1F3FD}\u200D\u{1F4BB}'],
    ['an emoji with a variation selector', '\u{1F3F3}\uFE0F\u200D\u{1F308}'],
    ['Persian', '\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645'],
    ['Devanagari', '\u0915\u094D\u200D\u0937'],
  ])('keeps the joiners of %s', (_name, text) => {
    expect(displayText(text)).toBe(text)
  })
})

describe('carriage returns', () => {
  it('[F2.10-AC4] leaves the CR of a CR LF pair and marks any other', () => {
    expect(displayText('a\r\nb\r\n')).toBe('a\r\nb\r\n')
    expect(displayText('a\rb')).toBe('a\\u000Db')
    expect(displayText('a\r\r\n')).toBe('a\\u000D\r\n')
    expect(displayText('a\r')).toBe('a\\u000D')
  })

  it('[F2.10-AC4] drops only the line-ending CR of a diff line', () => {
    expect(displayText(withoutCR('+a\r'))).toBe('+a')
    expect(displayText(withoutCR('+a\rb\r'))).toBe('+a\\u000Db')
  })
})
