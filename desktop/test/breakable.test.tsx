// @vitest-environment jsdom
import { act, type ReactNode } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, describe, expect, it } from 'vitest'
import { AttemptCompare } from '../src/AttemptCompare'
import { defaultPair } from '../src/compare'
import { I18nProvider } from '../src/i18n/context'
import { nodeView, reduceAll } from '../src/reducer'
import { agentScopeLongIdentifiers } from '../src/storybook/fixtures'
import { Breakable, breakParts } from '../src/ui/breakable'
import { EventLog } from '../src/ui/data'

// F2.8 FR3a (#232): identifiers wrap after `_`, `.` and `/`, and their text is not changed.
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

let root: Root | undefined
function mount(node: ReactNode): HTMLElement {
  const host = document.createElement('div')
  root = createRoot(host)
  act(() => root!.render(node))
  return host
}
afterEach(() => {
  act(() => root?.unmount())
  root = undefined
})

describe('breakParts', () => {
  it.each([
    ['changed_files_outside_scope', ['changed_', 'files_', 'outside_', 'scope']],
    ['src/internal/a_test.go', ['src/', 'internal/', 'a_', 'test.', 'go']],
    ['a__b../c', ['a__', 'b../', 'c']],
    ['./src', ['./src']],
    ['node_', ['node_']],
    ['scope failed. path a/b', ['scope failed. path a/', 'b']],
    ['git-inspection:failed', ['git-inspection:failed']],
    ['', ['']],
  ])('cuts %j after its separators only', (text, parts) => {
    expect(breakParts(text)).toEqual(parts)
  })
})

describe('Breakable', () => {
  it.each(['changed_files_outside_scope', './src/../a_b.go', 'noseparators', '<b>_x</b>', 'zażółć_gęślą/jaźń', ''])('keeps the text of %j exactly, with one hidden <wbr> per break', (text) => {
    const host = mount(<Breakable text={text} />)
    expect(host.textContent).toBe(text)
    expect(host.querySelectorAll('wbr')).toHaveLength(breakParts(text).length - 1)
    expect(host.querySelectorAll(':not(wbr[aria-hidden="true"])')).toHaveLength(0)
  })
})

describe('where identifiers are shown', () => {
  it('Compare breaks reasons, evidence and paths, and keeps their text', () => {
    const run = reduceAll(agentScopeLongIdentifiers)
    const node = nodeView(run, 'work')
    const pair = defaultPair(node)!
    const host = mount(
      <I18nProvider locale="en">
        <AttemptCompare run={run} node={node} kind="agent" from={pair.from} to={pair.to} onChange={() => undefined} />
      </I18nProvider>,
    )
    const reason = host.querySelector('[data-testid="cmp-reason"]')!
    expect(reason.textContent).toBe('changed_files_outside_scope')
    expect(reason.querySelectorAll('wbr')).toHaveLength(3)
    const path = 'src/internal/very_long_package_name/changed_files_scope_test.go'
    expect(host.querySelector('[data-testid="check-evidence"]')!.textContent).toBe(`json_predicate path=${path} diff=unavailable (git_inspection_failed)`)
    // A bare <wbr> is a space in the accessible name Chromium computes (the story smoke checks the name itself).
    expect(host.querySelectorAll('wbr:not([aria-hidden="true"])')).toHaveLength(0)
    expect(host.querySelector('[data-testid="changed-file"] .mono')!.textContent).toBe(path)
    expect(host.querySelector('[data-testid="cmp-previous-check"]')!.textContent).toBe('Previous check: changed_files_scope_check')
  })

  it('the event log keeps the text of each type and detail', () => {
    const host = mount(<EventLog rows={[{ sequence: 1, time: '10:00:00', type: 'attempt_started', node: 'build_all', detail: 'attempt 2/3' }]} emptyLabel="none" />)
    expect([...host.querySelectorAll('li>span')].map((e) => e.textContent)).toEqual(['001', '10:00:00', 'attempt_started', 'build_all · attempt 2/3'])
  })
})
