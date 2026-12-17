// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SegmentedControl } from '../src/ui/primitives'

// #220 D2: the shared SegmentedControl has a whole-control `disabled` and a sliding
// thumb that is measured after layout. jsdom does no layout, so widths are stubbed;
// ResizeObserver is stubbed to record the observed buttons and to fire on demand.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const segments = [
  { value: 'a', label: 'A', testId: 'seg-a' },
  { value: 'b', label: 'B', testId: 'seg-b' },
  { value: 'c', label: 'C', testId: 'seg-c', disabled: true },
]
let host: HTMLDivElement
let root: Root
let widths: Record<string, number>
let originalWidth: PropertyDescriptor | undefined
let originalLeft: PropertyDescriptor | undefined
let observers: { cb: () => void; observed: Element[]; disconnected: boolean }[]

beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
  widths = { A: 30, B: 50, C: 40 }
  observers = []
  originalWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth')
  originalLeft = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetLeft')
  const label = (el: HTMLElement) => el.textContent ?? ''
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get(this: HTMLElement) { return widths[label(this)] ?? 0 } })
  Object.defineProperty(HTMLElement.prototype, 'offsetLeft', { configurable: true, get(this: HTMLElement) { return label(this) === 'B' ? 33 : 0 } })
  vi.stubGlobal(
    'ResizeObserver',
    class {
      rec: (typeof observers)[number]
      constructor(cb: () => void) {
        this.rec = { cb, observed: [], disconnected: false }
        observers.push(this.rec)
      }
      observe(el: Element) {
        this.rec.observed.push(el)
      }
      disconnect() {
        this.rec.disconnected = true
      }
    },
  )
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  if (originalWidth) Object.defineProperty(HTMLElement.prototype, 'offsetWidth', originalWidth)
  if (originalLeft) Object.defineProperty(HTMLElement.prototype, 'offsetLeft', originalLeft)
  vi.unstubAllGlobals()
})

const show = (value: string, props: { disabled?: boolean; onChange?: (v: string) => void } = {}) => act(() => root.render(<SegmentedControl label="View" value={value} segments={segments} {...props} />))
const thumb = () => host.querySelector<HTMLElement>('.seg-thumb')

describe('SegmentedControl disabled', () => {
  it('disables every button when the whole control is disabled, and none otherwise [F2.5f-AC7]', () => {
    show('a', { disabled: true })
    expect([...host.querySelectorAll('button')].every((b) => b.disabled)).toBe(true)
    show('a')
    expect([...host.querySelectorAll('button')].map((b) => b.disabled)).toEqual([false, false, true])
  })
  it('does not call onChange for a disabled control or segment, and does for an enabled one', () => {
    const onChange = vi.fn()
    show('a', { disabled: true, onChange })
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="seg-b"]')!.click())
    show('a', { onChange })
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="seg-c"]')!.click())
    expect(onChange).not.toHaveBeenCalled()
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="seg-b"]')!.click())
    expect(onChange).toHaveBeenCalledWith('b')
  })
})

describe('SegmentedControl thumb', () => {
  it('measures the picked button after layout and moves with the value [F2.5f-AC7]', () => {
    show('a')
    expect(thumb()?.style.width).toBe('30px')
    expect(thumb()?.style.transform).toBe('translateX(0px)')
    expect(host.querySelector('.seg')?.className).toBe('seg measured')
    show('b')
    expect(thumb()?.style.width).toBe('50px')
    expect(thumb()?.style.transform).toBe('translateX(33px)')
  })
  it('draws no thumb, and lets the picked button draw its own background, until it can be measured (hidden control)', () => {
    widths = {}
    show('a')
    expect(thumb()).toBeNull()
    expect(host.querySelector('.seg')?.className).toBe('seg')
    expect(host.querySelector('button[aria-pressed="true"]')?.textContent).toBe('A')
  })
  it('drops the thumb when no segment is picked', () => {
    show('a')
    expect(thumb()).not.toBeNull()
    show('none')
    expect(thumb()).toBeNull()
    expect(host.querySelector('.seg')?.className).toBe('seg')
  })
  it('measures again when a button resizes, and keeps the last thumb while hidden', () => {
    show('a')
    widths = { A: 44, B: 50, C: 40 }
    act(() => observers.at(-1)!.cb())
    expect(thumb()?.style.width).toBe('44px')
    widths = {}
    act(() => observers.at(-1)!.cb())
    expect(thumb()?.style.width).toBe('44px')
  })
  it('observes every button and stops observing on unmount', () => {
    show('a')
    const o = observers.at(-1)!
    expect(o.observed).toHaveLength(3)
    act(() => root.unmount())
    expect(o.disconnected).toBe(true)
    root = createRoot(host)
  })
  it('works without ResizeObserver', () => {
    vi.stubGlobal('ResizeObserver', undefined)
    show('b')
    expect(thumb()?.style.width).toBe('50px')
  })
})
