// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { describe, expect, it } from 'vitest'
import nodeTypes from './fixtures/node-types.json'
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
    expect(inputs.every((i) => i.disabled)).toBe(true)
    expect([...host.querySelectorAll('button')].every((b) => b.disabled)).toBe(true)
    expect(host.querySelector('form')).toBeNull()
    expect(host.textContent).toContain('Secrets as environment')
    expect(host.textContent).toContain('edit the graph file as text')
    act(() => root.unmount())
  })
})
