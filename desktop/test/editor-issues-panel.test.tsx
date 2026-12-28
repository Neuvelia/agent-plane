import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { Analysis } from '../src/editor/doc'
import { ProblemsDrawer } from '../src/editor/IssuesPanel'

const parsed = (extra: Partial<Analysis>): Analysis => ({ status: 'ready', diagnostics: [], parseError: 'parse graph definition: yaml: broken', stale: false, ...extra })

function html(analysis: Analysis) {
  return renderToStaticMarkup(
    <>
      <ProblemsDrawer analysis={analysis} open onFocus={() => undefined} onRetry={() => undefined} />
    </>,
  )
}

describe('the parse issue position', () => {
  it('shows line and column when the engine located the failing node', () => {
    expect(html(parsed({ parseLine: 6, parseColumn: 5 }))).toContain('line 6, column 5')
  })
  it('shows the line alone when there is no column, and never invents one', () => {
    const out = html(parsed({ parseLine: 3 }))
    expect(out).toContain('line 3')
    expect(out).not.toContain('column')
  })
  it('shows no position when the engine named none', () => {
    const out = html(parsed({}))
    expect(out).not.toContain('mu mono')
    expect(out).not.toContain('column')
  })
})
