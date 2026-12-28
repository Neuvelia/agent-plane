import { EventEmitter } from 'node:events'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createEngineState, stopChild, type EngineStateName } from '../electron/engineState.cjs'

// Main's record of whether the engine process is there (F2.5 requirement 10, #506).

function engine() {
  const sent: EngineStateName[] = []
  return { sent, state: createEngineState({ publish: (s) => void sent.push(s) }) }
}
async function running() {
  const e = engine()
  const first = {}
  await e.state.start(async () => e.state.spawned(first))
  e.sent.length = 0
  return { ...e, first }
}

describe('engine state', () => {
  // roadmap: F2.5-AC11
  it('is stopped when the running engine exits', async () => {
    const { state, sent, first } = await running()
    state.exited(first)
    expect(sent).toEqual(['stopped'])
    expect(state.state()).toBe('stopped')
  })

  it('never says stopped during a planned restart', async () => {
    const { state, sent, first } = await running()
    const next = {}
    await state.start(async () => {
      state.exited(first)
      state.spawned(next)
    })
    expect(sent).toEqual(['starting', 'running'])
  })

  it('never says stopped for an engine serve refused before the fallback start', async () => {
    const { state, sent } = await running()
    await state.start(async () => {
      const refused = {}
      state.spawned(refused)
      state.exited(refused)
      state.spawned({})
    })
    expect(sent).toEqual(['starting', 'running'])
  })

  it('ignores a late exit of an old child', async () => {
    const { state, sent, first } = await running()
    await state.start(async () => state.spawned({}))
    state.exited(first)
    expect(state.state()).toBe('running')
    expect(sent).toEqual(['starting', 'running'])
  })

  it('ends a failed restart in stopped, and the next one can succeed and crash again', async () => {
    const { state, sent, first } = await running()
    state.exited(first)
    await expect(state.start(async () => Promise.reject(new Error('no binary')))).rejects.toThrow('no binary')
    expect(state.state()).toBe('stopped')
    const next = {}
    await state.start(async () => state.spawned(next))
    state.exited(next)
    expect(sent).toEqual(['stopped', 'starting', 'stopped', 'starting', 'running', 'stopped'])
  })

  it('ends in stopped when the engine dies during the restart', async () => {
    const { state, sent } = await running()
    await state.start(async () => {
      const next = {}
      state.spawned(next)
      state.exited(next)
    })
    expect(sent).toEqual(['starting', 'stopped'])
  })

  it('says nothing when the first start fails: main shows its error box and quits', async () => {
    const { state, sent } = engine()
    await expect(state.start(async () => Promise.reject(new Error('no binary')))).rejects.toThrow()
    expect(sent).toEqual([])
    expect(state.state()).toBe('starting')
  })

  it('says nothing once the app is quitting', async () => {
    const { state, sent, first } = await running()
    state.close()
    state.exited(first)
    expect(sent).toEqual([])
  })
})

describe('stopping the engine process', () => {
  afterEach(() => vi.useRealTimers())
  const child = (over: Record<string, unknown> = {}) => Object.assign(new EventEmitter(), { pid: 7, exitCode: null, signalCode: null, stdin: { end: vi.fn() }, kill: vi.fn() }, over)

  it('closes stdin, kills after the bound and resolves on exit', async () => {
    vi.useFakeTimers()
    const c = child()
    const done = stopChild(c)
    expect(c.stdin.end).toHaveBeenCalled()
    vi.advanceTimersByTime(1500)
    expect(c.kill).toHaveBeenCalled()
    c.emit('exit', 0)
    await done
  })

  it('does not wait for a child that never started, which emits no exit', async () => {
    await stopChild(child({ pid: undefined }))
    await stopChild(child({ signalCode: 'SIGKILL' }))
    await stopChild(null)
  })
})
