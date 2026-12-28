import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ACT_DELAY_MS, createLeaveGuard, leaveDialog, PERMISSION_MS, SAVE_TIMEOUT_MS } from '../electron/leaveGuard.cjs'

// The main-process half of "unsaved edits survive close and reload" (F2.1 requirement 18).

const CANCEL = 0
const DISCARD = 1
const SAVE = 2

function harness() {
  const answers: ((response: number) => void)[] = []
  const failures: (() => void)[] = []
  const deps = {
    ask: vi.fn(
      (_options: ReturnType<typeof leaveDialog>) =>
        new Promise<{ response: number }>((resolve, reject) => {
          answers.push((response) => resolve({ response }))
          failures.push(() => reject(new Error('no dialog')))
        }),
    ),
    requestSave: vi.fn((_id: number) => undefined),
    close: vi.fn(),
    destroy: vi.fn(),
    reload: vi.fn(),
  }
  const guard = createLeaveGuard(deps)
  /** One `will-prevent-unload`; true when the guard let the page unload. */
  const unload = () => {
    const event = { preventDefault: vi.fn() }
    guard.preventUnload(event)
    return event.preventDefault.mock.calls.length === 1
  }
  const close = () => {
    guard.closeRequested()
    return unload()
  }
  const answer = async (response: number) => {
    answers.shift()!(response)
    await vi.advanceTimersByTimeAsync(ACT_DELAY_MS)
  }
  const left = () => deps.close.mock.calls.length + deps.destroy.mock.calls.length + deps.reload.mock.calls.length
  return { guard, deps, unload, close, answer, answers, failures, left, saveId: () => deps.requestSave.mock.lastCall![0] }
}

beforeEach(() => {
  vi.useFakeTimers()
})
afterEach(() => {
  vi.useRealTimers()
})

describe('the question', () => {
  it('defaults and escapes to Cancel, and says what is being done', () => {
    for (const action of ['close', 'reload'] as const) {
      const d = leaveDialog(action)
      expect(d.buttons).toEqual(['Cancel', 'Discard', 'Save'])
      expect([d.defaultId, d.cancelId]).toEqual([0, 0])
    }
    expect(leaveDialog('close').message).toBe('Save your changes before closing?')
    expect(leaveDialog('reload').message).toBe('Save your changes before reloading?')
  })

  it('keeps the unload cancelled while it asks, and Cancel does nothing', async () => {
    const h = harness()
    expect(h.close()).toBe(false)
    expect(h.deps.ask.mock.lastCall![0].message).toBe(leaveDialog('close').message)
    await h.answer(CANCEL)
    expect(h.left()).toBe(0)
  })

  it('an unload nobody asked the window to close for is a reload, also after a cancelled close', async () => {
    const h = harness()
    h.close()
    await h.answer(CANCEL)
    h.unload()
    expect(h.deps.ask.mock.lastCall![0].message).toBe(leaveDialog('reload').message)
  })

  it('a second close or reload opens no second dialog and does not leave', () => {
    const h = harness()
    h.close()
    expect(h.close()).toBe(false)
    expect(h.unload()).toBe(false)
    expect(h.deps.ask).toHaveBeenCalledTimes(1)
  })

  it('a dialog that fails keeps the app open and can be asked again', async () => {
    const h = harness()
    h.close()
    h.failures.shift()!()
    await vi.advanceTimersByTimeAsync(ACT_DELAY_MS)
    expect(h.left()).toBe(0)
    h.close()
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })
})

describe('Discard', () => {
  it('closes the window without asking the page again', async () => {
    const h = harness()
    h.close()
    await h.answer(DISCARD)
    expect(h.deps.destroy).toHaveBeenCalledTimes(1)
  })

  it('reloads with a permission that lets exactly one unload through', async () => {
    const h = harness()
    h.unload()
    await h.answer(DISCARD)
    expect(h.deps.reload).toHaveBeenCalledTimes(1)
    expect(h.unload()).toBe(true)
    expect(h.unload()).toBe(false)
  })

  it('does not act in the turn of the answer, where Electron would ignore a reload', async () => {
    const h = harness()
    h.unload()
    await h.answer(CANCEL)
    h.unload()
    h.answers.shift()!(DISCARD)
    await vi.advanceTimersByTimeAsync(ACT_DELAY_MS - 1)
    expect(h.deps.reload).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(h.deps.reload).toHaveBeenCalledTimes(1)
  })

  it('a permission to reload that nothing used is dropped', async () => {
    const h = harness()
    h.unload()
    await h.answer(DISCARD)
    await vi.advanceTimersByTimeAsync(PERMISSION_MS)
    expect(h.unload()).toBe(false)
  })

  it('a permission to reload never lets a close discard', async () => {
    const h = harness()
    h.unload()
    await h.answer(DISCARD)
    expect(h.close()).toBe(false)
  })

  it('a permission does not survive a page that left without using it', async () => {
    const h = harness()
    h.unload()
    await h.answer(DISCARD)
    h.guard.pageGone()
    expect(h.unload()).toBe(false)
  })
})

describe('Save', () => {
  it.each([
    ['close', 'close'],
    ['reload', 'reload'],
  ] as const)('asks the page to save, then repeats the %s', async (action, repeated) => {
    const h = harness()
    if (action === 'close') h.close()
    else h.unload()
    await h.answer(SAVE)
    expect(h.left()).toBe(0)
    h.guard.answerSave(h.saveId(), true)
    expect(h.deps[repeated]).toHaveBeenCalledTimes(1)
    expect(h.left()).toBe(1)
    // The repeated action is not a permission: what was typed during the save is asked about again.
    expect(h.close()).toBe(false)
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })

  it.each([false, undefined, 'yes'])('stays open when the page answers %s', async (ok) => {
    const h = harness()
    h.close()
    await h.answer(SAVE)
    h.guard.answerSave(h.saveId(), ok)
    expect(h.left()).toBe(0)
    h.close()
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })

  it('a second close while the save runs does not leave and asks nothing', async () => {
    const h = harness()
    h.close()
    await h.answer(SAVE)
    expect(h.close()).toBe(false)
    expect(h.deps.ask).toHaveBeenCalledTimes(1)
  })

  it('an answer nobody asked for, or for another request, does nothing', async () => {
    const h = harness()
    h.guard.answerSave(1, true)
    h.close()
    h.guard.answerSave(1, true) // the question is still open
    await h.answer(SAVE)
    h.guard.answerSave(h.saveId() + 1, true)
    expect(h.left()).toBe(0)
  })

  it('gives up after the timeout: the late answer is ignored and the next close asks again', async () => {
    const h = harness()
    h.close()
    await h.answer(SAVE)
    const id = h.saveId()
    await vi.advanceTimersByTimeAsync(SAVE_TIMEOUT_MS)
    h.guard.answerSave(id, true)
    expect(h.left()).toBe(0)
    h.close()
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })

  it('a page that cannot be asked keeps the app open and askable', async () => {
    const h = harness()
    h.deps.requestSave.mockImplementationOnce(() => {
      throw new Error('gone')
    })
    h.close()
    await h.answer(SAVE)
    h.close()
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })
})

describe('a window that stops answering', () => {
  it('is closed only when it was asked to close and the page never answered', () => {
    const h = harness()
    h.guard.unresponsive()
    expect(h.left()).toBe(0)
    h.guard.closeRequested() // no will-prevent-unload follows: the page hangs
    h.guard.unresponsive()
    expect(h.deps.destroy).toHaveBeenCalledTimes(1)
  })

  it('is left open while its question is being answered', () => {
    const h = harness()
    h.close()
    h.guard.unresponsive()
    expect(h.left()).toBe(0)
  })
})

describe('a page that crashed or navigated', () => {
  it('ends the open question: its answer does nothing', async () => {
    const h = harness()
    h.close()
    h.guard.pageGone()
    await h.answer(DISCARD)
    expect(h.left()).toBe(0)
  })

  it('ends the running save', async () => {
    const h = harness()
    h.close()
    await h.answer(SAVE)
    h.guard.pageGone()
    h.guard.answerSave(h.saveId(), true)
    expect(h.left()).toBe(0)
    h.close()
    expect(h.deps.ask).toHaveBeenCalledTimes(2)
  })
})
