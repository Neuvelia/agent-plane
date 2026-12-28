import { describe, expect, it } from 'vitest'
import nodeTypes from './fixtures/node-types.json'
import { FIELD_TEXT, fieldText } from '../src/editor/inspector/fieldText'
import type { FieldDescriptor, NodeTypeDescriptor } from '../src/editor/types'

// F2.2: every descriptor id the sidecar sends has a label and help.
// node-types.json is pinned to the Go catalogue by cmd/agentplane/catalogue_test.go,
// so a descriptor added in Go without help text fails here.
function ids(fs: FieldDescriptor[] = []): string[] {
  return fs.flatMap((f) => [f.id, ...(f.item ? ids([f.item]) : []), ...ids(f.fields)])
}
const all = [...new Set(Object.values(nodeTypes as unknown as Record<string, NodeTypeDescriptor>).flatMap((t) => [...ids(t.config), ...ids(t.loop?.fields), ...ids(t.loop?.gate)]))].sort()

describe('field help catalogue', () => {
  it('covers every descriptor id', () => {
    expect(all.length).toBeGreaterThan(40)
    expect(all.filter((id) => !FIELD_TEXT[id]?.label.trim() || !FIELD_TEXT[id]?.help.trim())).toEqual([])
  })
  it('has no entries for ids the sidecar does not send', () => {
    expect(Object.keys(FIELD_TEXT).sort()).toEqual(all)
  })
  // F3.9a: the help must neither deny enforcement nor promise more than each mode does.
  it('says what the node policy does in audit and enforce mode', () => {
    const help = FIELD_TEXT['node.config.policy']?.help
    expect(help).not.toMatch(/nothing enforces/i)
    expect(help).toContain('In audit mode, the default, nothing is blocked')
    expect(help).toContain('network use is not seen')
    expect(help).toContain('In enforce mode')
    expect(help).toContain('This is not a sandbox.')
  })
  it('falls back to the key', () => {
    expect(fieldText('shell.config.command').label).toBe('Command')
    expect(fieldText('no.such.id', 'mystery')).toEqual({ label: 'mystery', help: '' })
  })
})
