// @vitest-environment jsdom
import { act, createElement } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, expect, it, vi } from 'vitest'
import { Menu } from '../src/editor/Menu'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

afterEach(() => vi.restoreAllMocks())

it('an open menu follows its button while the view moves, and stops when it closes', async () => {
  const frames = new Map<number, () => void>()
  let id = 0
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation((f) => (frames.set(++id, () => f(0)), id))
  vi.spyOn(window, 'cancelAnimationFrame').mockImplementation((n) => void frames.delete(n))
  const nextFrame = () => act(async () => [...frames].forEach(([n, f]) => (frames.delete(n), f())))

  const button = document.body.appendChild(document.createElement('button'))
  let left = 100
  button.getBoundingClientRect = () => new DOMRect(left, 50, 20, 20)
  const root = createRoot(document.body.appendChild(document.createElement('div')))
  const show = (open: boolean) =>
    act(async () => root.render(createElement(Menu, { open, anchor: { kind: 'element', el: button }, onClose: () => undefined, label: 'm', width: 200, testId: 'm', children: null })))
  const menuLeft = () => document.querySelector<HTMLElement>('[data-testid="m"]')?.style.left

  await show(true)
  expect(menuLeft()).toBe('100px')
  left = 160
  await nextFrame()
  expect(menuLeft()).toBe('160px')
  button.remove() // a step deleted meanwhile has no place to follow
  left = 0
  await nextFrame()
  expect(menuLeft()).toBe('160px')

  await show(false)
  expect(frames.size).toBe(0)
  await act(async () => root.unmount())
})
