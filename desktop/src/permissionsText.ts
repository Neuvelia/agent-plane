import type { MessageKey } from './i18n'
import { NOT_CHECKED, NOT_DECLARED, type CheckConfinement, type Permission } from './permissionsModel'

// F3.9c: the closed vocabulary of the permissions report in plain words. A value
// this build does not know is shown as received. A state says what this computer
// can do; only `applied` under enforce mode is ever worded as enforced.

export type Word = { key: MessageKey } | { raw: string }

const table =
  (words: Record<string, MessageKey>) =>
  (value: string): Word => {
    const key = Object.hasOwn(words, value) ? words[value] : undefined
    return key ? { key } : { raw: value }
  }

const nameWord = table({
  paths_write: 'permissions.name.paths_write',
  network: 'permissions.name.network',
  shell: 'permissions.name.shell',
  commands: 'permissions.name.commands',
})

/** The name of a permission. An Agent step has no command of its own, so there the words are neutral. */
export const permissionName = (name: string, nodeType: string): Word =>
  name === 'commands' && nodeType !== 'shell' ? { key: 'permissions.name.agentCommands' } : nameWord(name)

export const stateWord = table({
  prevented: 'permissions.state.prevented',
  contained: 'permissions.state.contained',
  delegated: 'permissions.state.delegated',
  detected: 'permissions.state.detected',
  unobserved: 'permissions.state.unobserved',
  unenforceable: 'permissions.state.unenforceable',
})

export const sourceWord = table({
  node: 'permissions.source.node',
  graph_default: 'permissions.source.graph_default',
})

export const modeWord = table({ audit: 'permissions.mode.audit', enforce: 'permissions.mode.enforce' })

/** The engine checks this Shell step's own start: only then do words about its command hold. */
const startChecked = (p: Permission, nodeType: string) => nodeType === 'shell' && p.state === 'prevented'

// Where that check holds, `shell: off` refuses every process of the step, its own command included.
function shellOff(p: Permission, mode: string, nodeType: string): MessageKey {
  if (startChecked(p, nodeType)) {
    if (mode === 'enforce' && p.applied) return 'permissions.request.shellOff'
    if (mode === 'audit') return 'permissions.request.shellOffAudit'
  }
  return 'permissions.request.off'
}

/** What the graph asks for. `values` are untrusted graph text, shown beside the words. */
export function requestWords(p: Permission, mode: string, nodeType: string): { word: Word; values: string[] } {
  if (p.request === NOT_DECLARED) return { word: { key: 'permissions.request.notDeclared' }, values: [] }
  if (p.request === 'unrestricted (declared)') return { word: { key: 'permissions.request.allowed' }, values: [] }
  if (p.request !== 'requested') return { word: { raw: p.request }, values: p.value }
  if (p.name === 'network' || p.name === 'shell') {
    if (p.value.join() !== 'off') return { word: { raw: p.value.join(', ') }, values: [] }
    return { word: { key: p.name === 'shell' ? shellOff(p, mode, nodeType) : 'permissions.request.off' }, values: [] }
  }
  return { word: { key: p.value.length === 0 ? 'permissions.request.none' : 'permissions.request.only' }, values: p.value }
}

/**
 * How far a restriction of a Shell step reaches: `commands` limits the step's own command only (F3.9 requirement 1), and
 * `network: off` takes away its network, not the Unix sockets that have a file path (requirement 14).
 */
export function requestNote(p: Permission, nodeType: string): Word | null {
  if (p.request !== 'requested' || !startChecked(p, nodeType)) return null
  if (p.name === 'commands') return { key: 'permissions.note.commands' }
  return p.name === 'network' ? { key: 'permissions.note.network' } : null
}

/** Whether this run holds the request, or only records it. Null when nothing is restricted. */
export function heldWord(p: Permission, mode: string): Word | null {
  if (p.request !== 'requested') return null
  if (mode === 'audit') return { key: 'permissions.held.audit' }
  if (!p.applied || mode !== 'enforce') return { key: 'permissions.held.no' }
  // Containment is a check at acceptance, not a sandbox: never "enforced".
  if (p.state === 'contained') return { key: 'permissions.held.contained' }
  return p.state === 'prevented' ? { key: 'permissions.held.enforced' } : null
}

/** The words for one check: who asks, where it stands, the limits, and what they leave open. */
export interface CheckWords {
  asked: MessageKey
  state: MessageKey
  limits: MessageKey[]
  note?: MessageKey
}

function checkState(c: CheckConfinement): MessageKey {
  if (c.held) return 'permissions.check.held'
  if (c.code === NOT_CHECKED) return 'permissions.check.notChecked'
  return c.code ? 'permissions.check.unavailable' : 'permissions.check.refused'
}

/** What a step's test command is held to, one sentence each, from the engine's typed fields only. */
export function checkLines(c: CheckConfinement): CheckWords {
  const limits: MessageKey[] = []
  if (c.network) limits.push('permissions.check.network')
  if (c.writes) limits.push(c.required ? 'permissions.check.writes' : 'permissions.check.writesPolicy')
  if (c.credentials) limits.push('permissions.check.credentials')
  if (c.localhost === 'private') limits.push('permissions.check.localhostPrivate')
  if (c.localhost === 'unavailable') limits.push('diagnostic.W_CONFINEMENT_LOCALHOST')
  return {
    asked: c.required ? 'permissions.check.required' : 'permissions.check.policy',
    state: checkState(c),
    limits,
    note: c.network && c.held ? 'permissions.note.network' : undefined,
  }
}
