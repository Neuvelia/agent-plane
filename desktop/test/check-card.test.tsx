// @vitest-environment jsdom
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { en } from '../src/i18n/en'
import { CheckCard } from '../src/inspector/parts'
import type { CheckView } from '../src/reducer'

// CheckCard keeps the F2.7 check facts that CheckResultView showed: duration, scope mode,
// an undetermined observed count and every evidence item (owner decision 2026-12-20,
// ADR-0072 amendment). It departs from the boards there.

const base: CheckView = { checkId: 'build-ready', kind: 'json_predicate', verdict: 'red', reason: 'predicate mismatch', evidence: [{ kind: 'json_predicate', source: 'json_predicate' }], durationMs: 12, checkedInputs: ['candidate'] }

// The item the engine records when a warn-mode scope check could not inspect Git.
const indeterminate: CheckView = {
  ...base,
  kind: 'changed_files_scope',
  verdict: 'green',
  reason: 'changed_files_scope_indeterminate',
  evidence: [{ kind: 'changed_files_scope', source: 'git', reference: { kind: 'diff', state: 'unavailable', reason: 'git_inspection_failed' } }],
  changedFilesScope: { mode: 'warn', allowedPaths: ['src/'], scopeRedacted: false, observedCount: 0 },
}

function card(check: CheckView): HTMLElement {
  const host = document.createElement('div')
  host.innerHTML = renderToStaticMarkup(
    <>
      <CheckCard check={check} />
    </>,
  )
  // Static rendering includes PixilUI styles that React hoists out of the card in the app.
  host.querySelectorAll('style').forEach(style => style.remove())
  return host
}
const text = (host: HTMLElement, id: string) => host.querySelector(`[data-testid="${id}"]`)?.textContent ?? ''

describe('check card', () => {
  it('shows the check duration in milliseconds [F2.7-AC1]', () => {
    expect(text(card(base), 'check-duration')).toBe('12 ms')
    expect(text(card({ ...base, durationMs: 0 }), 'check-duration')).toBe('0 ms')
  })

  it('shows every evidence item, one that has only a kind and a source included [F2.7-AC1]', () => {
    const host = card({ ...base, evidence: [...base.evidence, { kind: 'command', source: 'shell', exitCode: 1, stdout: 'boom\n' }] })
    const items = [...host.querySelectorAll('[data-testid="check-evidence"]')]
    expect(items).toHaveLength(2)
    expect(items[0]!.textContent).toContain('json_predicate')
    expect(items[1]!.textContent).toContain('command · shell')
    expect(items[1]!.textContent).toContain('boom')
  })

  it('shows the changed_files_scope mode, observed count and allowed paths', () => {
    const host = card({ ...base, kind: 'changed_files_scope', changedFilesScope: { mode: 'deny', allowedPaths: ['src/', 'docs/'], scopeRedacted: false, observedCount: 3 } })
    expect(text(host, 'check-scope-mode')).toBe('deny')
    expect(text(host, 'check-observed-count')).toBe('3')
    expect(text(host, 'check-allowed-paths')).toBe('src/, docs/')
  })

  it('says an undetermined observed count is not determined, never 0', () => {
    const host = card(indeterminate)
    expect(text(host, 'check-observed-count')).toBe(en['check.notDetermined'])
    expect(text(host, 'check-observed-count')).not.toBe('0')
    expect(host.textContent).not.toMatch(/\b0\b/)
    // No in-scope verdict is claimed for a scope that was not checked.
    expect(host.textContent).not.toContain(en['ri.check.inScope'])
  })

  it('withholds redacted allowed paths', () => {
    const host = card({ ...base, kind: 'changed_files_scope', changedFilesScope: { mode: 'deny', allowedPaths: ['SECRET/'], scopeRedacted: true, observedCount: 1 } })
    expect(text(host, 'check-allowed-paths')).toBe('redacted')
    expect(host.textContent).not.toContain('SECRET/')
  })
})
