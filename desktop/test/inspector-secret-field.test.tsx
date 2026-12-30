// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { describe, expect, it } from 'vitest'
import nodeTypes from './fixtures/node-types.json'
import { AdvancedSection } from '../src/editor/inspector/AdvancedSection'
import { FieldControl } from '../src/editor/inspector/FieldControl'
import type { NodeTypeDescriptor } from '../src/editor/types'

// F3.8 requirement 27: secret bindings are shown with a label and help text and cannot be changed here.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const cat = nodeTypes as unknown as Record<string, NodeTypeDescriptor>

describe.each(['agent', 'shell'])('the secret_env field of a %s node', (type) => {
  const field = cat[type]!.config!.find((f) => f.key === 'secret_env')!

  it('shows the binding with its help and offers no change', () => {
    const host = document.createElement('div')
    const root = createRoot(host)
    const commits: unknown[] = []
    act(() => root.render(<FieldControl field={field} value={{ ANTHROPIC_API_KEY: 'login' }} present inputs={{}} diags={[]} readOnly={false} nodeType={type} onCommit={(v) => commits.push(v)} />))
    const inputs = [...host.querySelectorAll('input')]
    expect(inputs.map((i) => i.value)).toEqual(['ANTHROPIC_API_KEY', 'login'])
    // Read-only, not disabled: the binding is reached with the keyboard.
    expect(inputs.every((i) => i.readOnly && !i.disabled)).toBe(true)
    expect(host.querySelector('button')).toBeNull()
    const described = host.querySelector('[role="group"]')!.getAttribute('aria-describedby')!
    expect(host.querySelector(`[id="${described}"]`)!.textContent).toContain('edit the graph file as text')
    expect(host.querySelector('form')).toBeNull()
    expect(host.textContent).toContain('Secrets as environment')
    expect(host.textContent).toContain('edit the graph file as text')
    act(() => root.unmount())
  })
})

describe('a secret_env of another shape, listed under Advanced', () => {
  it('is shown with no way to replace or remove it, unlike another key', () => {
    const host = document.createElement('div')
    const root = createRoot(host)
    const entries = [
      { key: 'secret_env', yaml: '- login', reason: 'shape' as const },
      { key: 'other', yaml: '1', reason: 'unknown' as const },
    ]
    const edits = { apply: async () => true, refusal: () => undefined } as unknown as Parameters<typeof AdvancedSection>[0]['edits']
    act(() => root.render(<AdvancedSection entries={entries} readOnly={false} edits={edits} prefix="config" onSet={() => []} />))
    const secret = host.querySelector('[data-testid="advanced-entry-secret_env"]')!
    expect(secret.textContent).toContain('- login')
    expect(secret.querySelector('input, button')).toBeNull()
    expect(host.querySelector('[data-testid="advanced-entry-other"] button')).not.toBeNull()
    act(() => root.unmount())
  })
})
