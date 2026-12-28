import { describe, expect, it } from 'vitest'
import capabilities from './fixtures/capabilities-linux.json'
import fixIssueOpen from './fixtures/graph-open-fix-issue.json'
import fixIssueValidate from './fixtures/graph-validate-fix-issue.json'
import type { ApiFailure } from '../src/api'
import type { CapabilityReport, CapabilityResult } from '../src/capabilities'
import type { Definition, OpenResponse } from '../src/editor/types'
import { preflightChecks, workspaceCountChecks } from '../src/newRunModel'
import type { NewRunPorts } from '../src/newRunPorts'
import { NewRunSession } from '../src/newRunSession'
import { attachSession } from '../src/useNewRun'
import type { AgentSettings, GraphGrantResult, RepositoryEntry, ValidationResult } from '../src/types'

// F2.5e requirement 2 and the failure behavior: ordering and grant rules of New run,
// over a hand-written fake of the bridge whose answers the test releases one by one.

type Validation = ValidationResult | ApiFailure

function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (e: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const flush = () => new Promise<void>((r) => setTimeout(r, 0))
const fixIssue = fixIssueOpen.definition as unknown as Definition
const valid: Validation = { status: 'valid', diagnostics: [] }

class FakeBridge implements NewRunPorts {
  closed: string[] = []
  started: { grant: string; inputs: string[] }[] = []
  recentReads = 0
  picks: ReturnType<typeof deferred<GraphGrantResult>>[] = []
  validations = new Map<string, ReturnType<typeof deferred<Validation>>>()
  startAnswer: { runId: string } | ApiFailure = { runId: 'run-1' }
  capabilityAnswer: Promise<CapabilityResult> = Promise.resolve({ kind: 'ok', report: capabilities as unknown as CapabilityReport })

  openGraph = () => this.nextPick()
  openRecentGraph = () => this.nextPick()
  recentGraphs = async () => {
    this.recentReads += 1
    return [{ id: 'r1', label: 'a.yaml' }]
  }
  closeGraph = async (grant: string) => {
    this.closed.push(grant)
    return true
  }
  validate = (grant: string) => this.validation(grant).promise
  document = async () => ({ text: 'x', hash: 'h0', definition: fixIssue })
  // The fixture's Agent workspace is a listed root, so its start is not blocked (F2.14 requirement 9).
  repositories: NewRunPorts['repositories'] = async () => [{ id: 'repo', label: 'repo', status: 'ready', path: '/work/repo' }]
  edit: NewRunPorts['edit'] = async () => ({ ok: false as const, code: 'x', message: 'x' })
  save: NewRunPorts['save'] = async () => ({ kind: 'failed' as const, code: 'x', message: 'x' })
  start = async (grant: string, inputs: string[]) => {
    this.started.push({ grant, inputs })
    return this.startAnswer
  }
  capabilities = () => this.capabilityAnswer
  agentReads = 0
  agentAnswer: () => Promise<AgentSettings> = async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [] })
  agentSettings = () => {
    this.agentReads += 1
    return this.agentAnswer()
  }

  validation(grant: string) {
    if (!this.validations.has(grant)) this.validations.set(grant, deferred<Validation>())
    return this.validations.get(grant)!
  }
  private nextPick() {
    const d = deferred<GraphGrantResult>()
    this.picks.push(d)
    return d.promise
  }
}

const granted = (grant: string): GraphGrantResult => ({ ok: true, grant, label: `${grant}.yaml`, exists: true })

// The fixture graph has an Agent node: it starts only from its confirmation summary (F2.14 requirement 11).
function confirmAndRun(session: NewRunSession, onStarted: (runId: string) => void = () => undefined) {
  session.review()
  return session.run(onStarted)
}

async function chosen(bridge: FakeBridge, session: NewRunSession, grant: string) {
  const done = session.chooseFile()
  bridge.picks.at(-1)!.resolve(granted(grant))
  await done
}

describe('New run session: picks and grants', () => {
  it('drops a late answer for a graph that is no longer chosen and releases its grant', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    await chosen(bridge, session, 'B')
    expect(bridge.closed).toEqual(['A'])
    bridge.validation('B').resolve(valid)
    await flush()
    bridge.validation('A').resolve({ status: 'invalid', diagnostics: [{ severity: 'error', code: 'X', message: 'from A' }] })
    await flush()
    expect(session.snapshot()).toMatchObject({ graph: { grant: 'B' }, validation: valid, validating: false })
  })

  it('only the newest pick counts; the grant of an older pick is released', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    const first = session.chooseFile()
    const second = session.chooseFile()
    bridge.picks[1]!.resolve(granted('B'))
    await second
    bridge.picks[0]!.resolve(granted('A'))
    await first
    expect(session.snapshot().graph?.grant).toBe('B')
    expect(bridge.closed).toEqual(['A'])
  })

  it('a grant that arrives after the screen was left is released, and the chosen one is released on leaving', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    const late = session.chooseFile()
    session.dispose()
    bridge.picks.at(-1)!.resolve(granted('B'))
    await late
    expect(bridge.closed.sort()).toEqual(['A', 'B'])
  })

  it('a failed pick is not a refused start, and the recent list is read again', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start()
    await flush()
    const done = session.chooseRecent({ id: 'r1', label: 'a.yaml' })
    bridge.picks.at(-1)!.resolve({ ok: false, code: 'not_found', message: 'that graph is no longer in the list' })
    await done
    await flush()
    expect(session.snapshot()).toMatchObject({ pickError: 'that graph is no longer in the list', startError: null, graph: null })
    expect(bridge.recentReads).toBe(2)
  })

  it('a dialog that throws shows a pick error instead of an unhandled rejection', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    const done = session.chooseFile()
    bridge.picks.at(-1)!.reject(new Error('IPC failed'))
    await done
    expect(session.snapshot().pickError).toBe('IPC failed')
  })
})

describe('New run session: starting', () => {
  it('starts with the filled inputs and cannot change graph while starting', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start() // reads the repository list: an Agent graph starts only with a listed workspace
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', '#142')
    let runId = ''
    const running = confirmAndRun(session, (id) => (runId = id))
    expect(session.snapshot().busy).toBe(true)
    await session.chooseFile() // ignored while starting
    expect(bridge.picks).toHaveLength(1)
    await running
    expect(bridge.started).toEqual([{ grant: 'A', inputs: ['issue=#142'] }])
    expect(runId).toBe('run-1')
  })

  it('a refused start shows the engine message and diagnostics', async () => {
    const bridge = new FakeBridge()
    bridge.startAnswer = { message: 'the graph file is not valid', diagnostics: [{ severity: 'error', code: 'E', message: 'bad' }] }
    const session = new NewRunSession(bridge)
    session.start() // reads the repository list: an Agent graph starts only with a listed workspace
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    await confirmAndRun(session)
    expect(session.snapshot()).toMatchObject({ busy: false, startError: bridge.startAnswer })
  })
})

describe('New run session: checks', () => {
  it('an unavailable capability report makes the Codex row warn', async () => {
    const bridge = new FakeBridge()
    const report = deferred<CapabilityResult>()
    bridge.capabilityAnswer = report.promise
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(fixIssueValidate)
    await flush()
    expect(session.snapshot().capabilities).toBe('loading')
    report.resolve({ kind: 'failed', status: 500 })
    await report.promise
    await flush()
    const s = session.snapshot()
    const agent = preflightChecks({ chosen: true, validating: false, validation: s.validation, validationError: null, def: s.def, capabilities: s.capabilities, values: {} }).find((c) => c.id === 'agent')
    expect(agent).toMatchObject({ tone: 'warn', title: 'newrun.check.codex.unknown' })
  })

  it('checking again keeps the typed values and the shown result until the answer arrives', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', '#142')
    bridge.validations.delete('A')
    session.recheck()
    expect(session.snapshot()).toMatchObject({ validation: valid, validating: false })
    bridge.validation('A').resolve({ status: 'invalid', diagnostics: [{ severity: 'error', code: 'E', message: 'saved with an error' }] })
    await flush()
    expect(session.snapshot()).toMatchObject({ values: { issue: '#142' }, validation: { status: 'invalid' } })
  })

  it('an engine that cannot be reached leaves the graph unchecked with the reason', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    bridge.validation('A').reject(new Error('the agentplane sidecar is not running'))
    await flush()
    expect(session.snapshot()).toMatchObject({ validation: null, validationError: 'the agentplane sidecar is not running', validating: false })
  })
})

describe('New run session: uncommitted-file counts', () => {
  it('checking again replaces the counts with the new answer, and an answer without them shows none [F2.5e-AC4]', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve({ ...valid, node_info: { fix: { workspace_state: { status: 'counted', modified: 3, untracked: 1 } } } })
    await flush()
    const rows = () => workspaceCountChecks(session.snapshot().validation)
    expect(rows()).toMatchObject([{ id: 'count:fix', tone: 'warn', titleParams: { modified: 3, untracked: 1 } }])
    bridge.validations.delete('A')
    session.recheck()
    bridge.validation('A').resolve({ ...valid, node_info: { fix: { workspace_state: { status: 'counted', modified: 0, untracked: 0 } } } })
    await flush()
    expect(rows()).toMatchObject([{ tone: 'idle', title: 'newrun.check.count.clean' }])
    bridge.validations.delete('A')
    session.recheck()
    bridge.validation('A').resolve(valid)
    await flush()
    expect(rows()).toEqual([])
  })
})

describe('New run session: review findings', () => {
  it('a pick that resolves while a run is starting keeps the graph and releases the new grant', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start() // reads the repository list: an Agent graph starts only with a listed workspace
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', '#142')
    const pick = session.chooseRecent({ id: 'r1', label: 'a.yaml' }) // the dialog is still open
    const start = deferred<{ runId: string }>()
    bridge.start = async (grant, inputs) => {
      bridge.started.push({ grant, inputs })
      return start.promise
    }
    const running = confirmAndRun(session)
    bridge.picks.at(-1)!.resolve(granted('B'))
    await pick
    expect(session.snapshot()).toMatchObject({ graph: { grant: 'A' }, values: { issue: '#142' }, busy: true })
    expect(bridge.closed).toEqual(['B'])
    start.resolve({ runId: 'run-1' })
    await running
    expect(bridge.started).toEqual([{ grant: 'A', inputs: ['issue=#142'] }])
  })

  it('an older check of the same graph that answers last does not replace a newer one', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    const older = deferred<Validation>()
    const newer = deferred<Validation>()
    const answers = [older, newer]
    bridge.validate = () => answers.shift()!.promise
    session.recheck()
    session.recheck()
    newer.resolve(valid)
    await flush()
    older.resolve({ status: 'invalid', diagnostics: [{ severity: 'error', code: 'E', message: 'old file' }] })
    await flush()
    expect(session.snapshot().validation).toEqual(valid)
  })
})

describe('New run lifetime (attachSession)', () => {
  class Target {
    listeners = new Set<() => void>()
    addEventListener = (_: string, l: () => void) => void this.listeners.add(l)
    removeEventListener = (_: string, l: () => void) => void this.listeners.delete(l)
  }
  const microtask = () => new Promise<void>((r) => queueMicrotask(r))

  it('a StrictMode remount keeps the session; a real unmount releases the chosen grant', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge, { grant: 'A', label: 'a.yaml' })
    const mounts = { current: 0 }
    const target = new Target()
    attachSession(session, target, mounts)() // StrictMode: mount, unmount...
    const cleanup = attachSession(session, target, mounts) // ...and mount again at once
    await microtask()
    expect(bridge.closed).toEqual([])
    cleanup()
    await microtask()
    expect(bridge.closed).toEqual(['A'])
    expect(target.listeners.size).toBe(0)
  })

  it('coming back to the window checks the chosen graph again', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge, { grant: 'A', label: 'a.yaml' })
    const target = new Target()
    attachSession(session, target, { current: 0 })
    bridge.validation('A').resolve(valid)
    await flush()
    let checks = 0
    bridge.validate = async () => {
      checks += 1
      return valid
    }
    for (const l of target.listeners) l()
    await flush()
    expect(checks).toBe(1)
  })
})

describe('New run session: first frame', () => {
  it('a graph passed in (Inbox "Open graph") is shown as being checked before the check starts', () => {
    const s = new NewRunSession(new FakeBridge(), { grant: 'A', label: 'a.yaml' }).snapshot()
    expect(s).toMatchObject({ validating: true, validation: null, validationError: null })
    expect(preflightChecks({ chosen: true, validating: s.validating, validation: s.validation, validationError: s.validationError, def: s.def, capabilities: s.capabilities, values: s.values })[0]).toMatchObject({ tone: 'pending' })
  })
})

describe('[F2.13-AC11] New run session: Run waits for a pending repository pick', () => {
  const ready = async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start() // reads the repository list: an Agent graph starts only with a listed workspace
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    return { bridge, session }
  }

  it('run() starts nothing while a pick is pending, and starts again once it is cancelled', async () => {
    const { bridge, session } = await ready()
    session.pickRepository('fix', '/srv/beta')
    await confirmAndRun(session)
    expect(bridge.started).toEqual([])
    session.cancelPending()
    await confirmAndRun(session)
    expect(bridge.started).toHaveLength(1)
  })

  it('run() starts nothing while a save is in progress', async () => {
    const { bridge, session } = await ready()
    const held = deferred<{ ok: false; code: string; message: string }>()
    bridge.edit = () => held.promise
    session.pickRepository('fix', '/srv/beta')
    const saving = session.savePending()
    await flush()
    expect(session.snapshot().saving).toBe(true)
    await confirmAndRun(session)
    expect(bridge.started).toEqual([])
    held.resolve({ ok: false, code: 'x', message: 'refused' })
    await saving
    expect(session.snapshot()).toMatchObject({ saving: false, saveProblem: { kind: 'failed', message: 'refused' } })
  })

  it('after a conflict the save ends at once, and a Save before the file was read again sends nothing; then it uses the fresh hash', async () => {
    const { bridge, session } = await ready()
    const reread = deferred<{ text: string; hash: string; definition: Definition }>()
    const saves: string[] = []
    bridge.edit = async (_grant, text) => ({ ok: true, doc: { ...(fixIssueOpen as unknown as OpenResponse), text, hash: 'edited' } })
    bridge.save = async (_grant, baseHash) => {
      saves.push(baseHash)
      return baseHash === 'h1' ? { kind: 'saved', hash: 'h2' } : { kind: 'conflict', currentHash: 'h1' }
    }
    bridge.document = () => reread.promise
    session.pickRepository('fix', '/srv/beta')
    await session.savePending()
    // The re-read has not answered: the conflict is shown, nothing is under way, and the stale hash is not sent again.
    expect(session.snapshot()).toMatchObject({ saving: false, saveProblem: { kind: 'conflict' }, pending: { fix: '/srv/beta' } })
    await session.savePending()
    expect(saves).toEqual(['h0'])
    reread.resolve({ text: 'y', hash: 'h1', definition: fixIssue })
    await flush()
    await session.savePending()
    expect(saves).toEqual(['h0', 'h1'])
    expect(session.snapshot()).toMatchObject({ saving: false, saveProblem: null, pending: {} })
  })

  it('after a conflict a failed re-read ends with the conflict shown, not a save under way, and sends no stale hash', async () => {
    const { bridge, session } = await ready()
    const saves: string[] = []
    bridge.edit = async (_grant, text) => ({ ok: true, doc: { ...(fixIssueOpen as unknown as OpenResponse), text, hash: 'edited' } })
    bridge.save = async (_grant, baseHash) => {
      saves.push(baseHash)
      return { kind: 'conflict', currentHash: 'h1' }
    }
    bridge.document = () => Promise.reject(new Error('unreachable'))
    session.pickRepository('fix', '/srv/beta')
    await session.savePending()
    await flush()
    expect(session.snapshot()).toMatchObject({ saving: false, saveProblem: { kind: 'conflict' } })
    session.pickRepository('fix', '/srv/beta')
    await session.savePending()
    expect(saves).toEqual(['h0'])
  })

  it('a pick equal to the file\'s workspace is dropped when the file is read again, so Run is not stuck', async () => {
    const { bridge, session } = await ready()
    session.pickRepository('fix', '/work/repo')
    session.recheck()
    await flush()
    expect(session.snapshot().pending).toEqual({})
    await confirmAndRun(session)
    expect(bridge.started).toHaveLength(1)
  })
})

describe('[F2.13-AC7] New run session: reading the repository list', () => {
  const entry = (id: string): RepositoryEntry => ({ id, label: id, status: 'ready', path: `/srv/${id}` })

  it('an answer overtaken by a later read is dropped', async () => {
    const bridge = new FakeBridge()
    const answers = [deferred<RepositoryEntry[]>(), deferred<RepositoryEntry[]>()]
    let reads = 0
    bridge.repositories = () => answers[reads++]!.promise
    const session = new NewRunSession(bridge)
    session.start()
    session.recheck()
    answers[1]!.resolve([entry('new')])
    await flush()
    answers[0]!.resolve([entry('old')])
    await flush()
    expect(session.snapshot().repositories).toEqual([entry('new')])
  })

  it('a failed read keeps the last list that was read', async () => {
    const bridge = new FakeBridge()
    bridge.repositories = async () => [entry('alpha')]
    const session = new NewRunSession(bridge)
    session.start()
    await flush()
    bridge.repositories = async () => {
      throw new Error('down')
    }
    session.recheck()
    await flush()
    expect(session.snapshot().repositories).toEqual([entry('alpha')])
  })
})

describe('[F2.14-AC2] New run session: an Agent graph starts only from its confirmation summary', () => {
  const ready = async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start() // reads the repository list: an Agent graph starts only with a listed workspace
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    return { bridge, session }
  }

  it('run() sends nothing until review() opened the summary, and back() closes it without starting', async () => {
    const { bridge, session } = await ready()
    await session.run(() => undefined)
    expect(bridge.started).toEqual([])
    session.review()
    expect(session.snapshot().reviewing).toBe(true)
    session.back()
    await session.run(() => undefined)
    expect(bridge.started).toEqual([])
    session.review()
    await Promise.all([session.run(() => undefined), session.run(() => undefined)])
    expect(bridge.started).toHaveLength(1)
    expect(session.snapshot().reviewing).toBe(false)
  })

  it('the summary does not open while a repository pick is pending, and the graph cannot change while it is open', async () => {
    const { bridge, session } = await ready()
    session.pickRepository('fix', '/srv/beta')
    session.review()
    expect(session.snapshot().reviewing).toBe(false)
    session.cancelPending()
    session.review()
    await session.chooseFile()
    session.pickRepository('fix', '/srv/beta')
    expect(bridge.picks).toHaveLength(1)
    expect(session.snapshot().pending).toEqual({})
  })

  it('reads main\'s agent settings for an Agent graph, keeps the last view when a read fails, and drops an overtaken answer', async () => {
    const { bridge, session } = await ready()
    const first = { catalogue: 'ok' as const, ignored: false, pending: false, adapters: [] }
    expect(session.snapshot().agents).toEqual(first)
    bridge.agentAnswer = () => Promise.reject(new Error('main did not answer'))
    session.review()
    await flush()
    expect(session.snapshot().agents).toEqual(first)
    const slow = deferred<AgentSettings>()
    bridge.agentAnswer = () => slow.promise
    session.recheck()
    bridge.agentAnswer = async () => ({ ...first, pending: true })
    session.recheck()
    await flush()
    slow.resolve({ ...first, ignored: true })
    await flush()
    expect(session.snapshot().agents).toEqual({ ...first, pending: true })
  })
})

describe('[F2.14-AC2] New run session: an empty or unlisted Agent workspace blocks the start (requirement 9)', () => {
  const ready = async (repositories: NewRunPorts['repositories']) => {
    const bridge = new FakeBridge()
    bridge.repositories = repositories
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    return { bridge, session }
  }

  it('a workspace not in the list: the summary does not open and nothing is sent', async () => {
    const { bridge, session } = await ready(async () => [{ id: 'o', label: 'o', status: 'ready', path: '/srv/other' }])
    session.review()
    expect(session.snapshot().reviewing).toBe(false)
    await confirmAndRun(session)
    expect(bridge.started).toEqual([])
  })

  it('a list that has not been read: the summary does not open and nothing is sent', async () => {
    const { bridge, session } = await ready(async () => null)
    await confirmAndRun(session)
    expect(session.snapshot().reviewing).toBe(false)
    expect(bridge.started).toEqual([])
  })
})

describe('New run session: the reviewed graph', () => {
  it('starts with the version shown, and on graph_changed checks the graph again and keeps the inputs', async () => {
    const bridge = new FakeBridge()
    const versions: (string | undefined)[] = []
    let onDisk = 'v1'
    bridge.document = async () => ({ text: 'x', hash: 'h0', definition: fixIssue, version: onDisk })
    bridge.start = async (_grant: string, _inputs: string[], _max?: number, version?: string) => {
      versions.push(version)
      return version === onDisk ? { runId: 'run-1' } : { code: 'graph_changed', message: 'changed', diagnostics: [] }
    }
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', '#142')
    onDisk = 'v2'
    await confirmAndRun(session)
    await flush()
    expect(session.snapshot()).toMatchObject({ startError: { code: 'graph_changed' }, values: { issue: '#142' }, reviewing: false, busy: false })
    let started = ''
    await confirmAndRun(session, (id) => (started = id))
    expect(versions).toEqual(['v1', 'v2'])
    expect(started).toBe('run-1')
  })

  it.each([
    ['answers', valid],
    ['fails', { message: 'unreachable', diagnostics: [] }],
  ] as [string, Validation][])('sends nothing more until the check after graph_changed ends (it %s)', async (_name, answer) => {
    const bridge = new FakeBridge()
    const versions: (string | undefined)[] = []
    let onDisk = 'v1'
    bridge.document = async () => ({ text: 'x', hash: 'h0', definition: fixIssue, version: onDisk })
    bridge.start = async (_grant: string, _inputs: string[], _max?: number, version?: string) => {
      versions.push(version)
      return version === onDisk ? { runId: 'run-1' } : { code: 'graph_changed', message: 'changed', diagnostics: [] }
    }
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    onDisk = 'v2'
    bridge.validations.delete('A')
    const refused = confirmAndRun(session)
    await flush()
    await confirmAndRun(session)
    expect(session.snapshot().busy).toBe(true)
    expect(versions).toEqual(['v1'])
    bridge.validation('A').resolve(answer)
    await refused
    expect(session.snapshot()).toMatchObject({ busy: false, reviewing: false, startError: { code: 'graph_changed' } })
    await confirmAndRun(session)
    expect(versions).toEqual(['v1', 'v2'])
  })
})

describe('New run session: the engine went away (F2.5 requirement 11)', () => {
  it('a restored graph stays chosen and is checked again (#505)', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', 'typed by the person')
    session.lost(['another graph'])
    bridge.validations.delete('A')
    session.reconnect()
    await flush()
    expect(bridge.validations.has('A')).toBe(true)
    bridge.validation('A').resolve(valid)
    await flush()
    expect(session.snapshot()).toMatchObject({ graph: { grant: 'A' }, validation: valid, values: { issue: 'typed by the person' } })
    expect(session.snapshot().disconnected).not.toBe(true)
  })

  it('focus during a stop and the restart keeps the form and the pending pick (#505)', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.pickRepository('fix', '/work/other')
    const kept = { def: fixIssue, pending: { fix: '/work/other' } }
    // A read that fails prunes nothing, stopped or not yet told.
    bridge.document = async () => null as never
    bridge.validations.delete('A')
    session.recheck()
    bridge.validation('A').reject(new Error('the agentplane sidecar is not running'))
    await flush()
    expect(session.snapshot()).toMatchObject(kept)
    session.stopped()
    bridge.validations.delete('A')
    session.recheck()
    expect(bridge.validations.has('A')).toBe(false)
    expect(session.snapshot()).toMatchObject(kept)
    bridge.document = async () => ({ text: 'x', hash: 'h0', definition: fixIssue })
    session.reconnect()
    bridge.validation('A').resolve(valid)
    await flush()
    expect(session.snapshot()).toMatchObject({ ...kept, validation: valid })
  })

  it('a definition kept because the file could not be read keeps its own version', async () => {
    const bridge = new FakeBridge()
    const versions: (string | undefined)[] = []
    bridge.document = async () => ({ text: 'x', hash: 'h0', definition: fixIssue, version: 'shown' })
    bridge.start = async (_grant: string, _inputs: string[], _max?: number, version?: string) => {
      versions.push(version)
      return { runId: 'run-1' }
    }
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    bridge.document = async () => null as never
    bridge.validations.delete('A')
    session.recheck()
    bridge.validation('A').resolve({ ...valid, version: 'on disk now' } as Validation)
    await flush()
    await confirmAndRun(session)
    expect(versions).toEqual(['shown'])
  })

  it('keeps what was typed, refuses to start, and keeps it when the graph is chosen again', async () => {
    const bridge = new FakeBridge()
    const session = new NewRunSession(bridge)
    session.start()
    await chosen(bridge, session, 'A')
    bridge.validation('A').resolve(valid)
    await flush()
    session.setValue('issue', 'typed by the person')
    session.lost(['A'])
    session.recheck()
    await confirmAndRun(session)
    expect(bridge.started).toEqual([])
    expect(session.snapshot()).toMatchObject({ disconnected: true, validation: null, validationError: 'Choose the graph again.', values: { issue: 'typed by the person' } })
    session.reconnect()
    const again = session.chooseFile()
    bridge.picks.at(-1)!.resolve({ ok: true, grant: 'B', label: 'A.yaml', exists: true })
    await again
    expect(session.snapshot()).toMatchObject({ disconnected: false, graph: { grant: 'B' }, values: { issue: 'typed by the person' } })
  })
})
