import { describe, expect, it } from 'vitest'
import { format, translate } from '../src/i18n'
import { en } from '../src/i18n/en'

describe('catalogue', () => {
  it('no message is empty', () => {
    for (const [k, v] of Object.entries(en)) expect(v.trim(), k).not.toBe('')
  })
  it('plural messages use only the one and other forms', () => {
    for (const [k, v] of Object.entries(en)) {
      for (const plural of v.matchAll(/\{\w+, plural,((?:\s*\w+ \{[^{}]*\})+)\s*\}/g)) {
        const forms = [...plural[1]!.matchAll(/(\w+) \{[^{}]*\}/g)].map((m) => m[1]!)
        expect(forms, k).toContain('other')
        for (const form of forms) expect(['one', 'other'], k).toContain(form)
      }
    }
  })
})

describe('plurals', () => {
  it('picks one for 1 and other for the rest', () => {
    expect(translate('run.events', { count: 1 })).toBe('1 event')
    expect(translate('run.events', { count: 0 })).toBe('0 events')
    expect(translate('run.events', { count: 5 })).toBe('5 events')
  })
  it('writes the count with English digit grouping', () => {
    expect(translate('run.events', { count: 12345 })).toBe('12,345 events')
  })
})

describe('format', () => {
  it('substitutes parameters and leaves unknown ones visible', () => {
    expect(format('Retrying {n}/{max}', { n: 2, max: 3 })).toBe('Retrying 2/3')
    expect(format('Hello {who}')).toBe('Hello {who}')
  })
  it('never interprets parameter values', () => {
    expect(format('x {a}', { a: '{b} {n, plural, other {boom}}' })).toBe('x {b} {n, plural, other {boom}}')
  })
  it('passes user text in any alphabet through unchanged', () => {
    expect(format('Hello {who}', { who: 'Zoë Żółć 日本語' })).toBe('Hello Zoë Żółć 日本語')
  })
  it('falls back to the key for an unknown key', () => {
    // @ts-expect-error deliberately not a catalogue key
    expect(translate('no.such.key')).toBe('no.such.key')
  })
})
