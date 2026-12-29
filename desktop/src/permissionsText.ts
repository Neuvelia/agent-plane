import type { MessageKey } from './i18n'
import { NOT_DECLARED, type Permission } from './permissionsModel'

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

export const permissionName = table({
  paths_write: 'permissions.name.paths_write',
  network: 'permissions.name.network',
  shell: 'permissions.name.shell',
  commands: 'permissions.name.commands',
})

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

/** What the graph asks for. `values` are untrusted graph text, shown beside the words. */
export function requestWords(p: Permission, mode: string): { word: Word; values: string[] } {
  if (p.request === NOT_DECLARED) return { word: { key: 'permissions.request.notDeclared' }, values: [] }
  if (p.request === 'unrestricted (declared)') return { word: { key: 'permissions.request.allowed' }, values: [] }
  if (p.request !== 'requested') return { word: { raw: p.request }, values: p.value }
  if (p.name === 'network' || p.name === 'shell') {
    if (p.value.join() !== 'off') return { word: { raw: p.value.join(', ') }, values: [] }
    if (p.name === 'network') return { word: { key: 'permissions.request.off' }, values: [] }
    // `shell: off` refuses every process of the step, its own command included.
    return { word: { key: mode === 'enforce' ? 'permissions.request.shellOff' : 'permissions.request.shellOffAudit' }, values: [] }
  }
  return { word: { key: p.value.length === 0 ? 'permissions.request.none' : 'permissions.request.only' }, values: p.value }
}

/** `commands` limits the step's own command only; what it starts is not limited (F3.9 requirement 1). */
export function requestNote(p: Permission): Word | null {
  return p.name === 'commands' && p.request === 'requested' ? { key: 'permissions.note.commands' } : null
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
