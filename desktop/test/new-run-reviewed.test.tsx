import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { isBodyAllowed } from '../electron/allowlist.cjs'
import { startRun, validateGraph } from '../src/api'
import { runGrant } from '../src/editor/api'
import { shownVersion } from '../src/editor/doc'
import { I18nProvider } from '../src/i18n/context'
import { StartRefusalRow } from '../src/NewRunSummary'
import { GRAPH_CHANGED } from '../src/newRunSession'

// ADR-0021: a start names the reviewed graph version, and New run says when the file holds another one.

function bridge(answer: { status: number; body: unknown }) {
  const sent: unknown[] = []
  Object.assign(globalThis, { window: { agentplane: { request: async (_method: string, _path: string, body?: unknown) => (sent.push(body), answer) } } })
  return sent
}

describe('the reviewed graph version over the bridge', () => {
  it('validate keeps the version and the start sends it in an allowed body', async () => {
    bridge({ status: 200, body: { status: 'valid', diagnostics: [], version: 'sha256-v0:aa' } })
    expect(await validateGraph('g')).toMatchObject({ version: 'sha256-v0:aa' })
    const sent = bridge({ status: 202, body: { run_id: 'r' } })
    await startRun('g', [], undefined, 'sha256-v0:aa')
    expect(sent).toEqual([{ graph_grant: 'g', inputs: [], graph_version: 'sha256-v0:aa' }])
    expect(isBodyAllowed('POST', '/runs', sent[0])).toBe(true)
  })

  it('the editor sends the version of the draft it shows, and none while its check is out of date', async () => {
    const sent = bridge({ status: 202, body: { run_id: 'r' } })
    const shown = { status: 'ready' as const, diagnostics: [], version: 'sha256-v0:aa', stale: false }
    await runGrant('g', [], shownVersion(shown))
    await runGrant('g', [], shownVersion({ ...shown, stale: true }))
    expect(sent).toEqual([{ graph_grant: 'g', inputs: [], graph_version: 'sha256-v0:aa' }, { graph_grant: 'g', inputs: [] }])
  })

  it('shows its own text for a changed graph, in English and Polish', () => {
    const shown = (locale: 'en' | 'pl') =>
      renderToStaticMarkup(
        <I18nProvider locale={locale}>
          <StartRefusalRow failure={{ code: GRAPH_CHANGED, message: 'engine text', diagnostics: [] }} fallbackTitle="x" />
        </I18nProvider>,
      )
    expect(shown('en')).toContain('the graph file changed since it was shown')
    expect(shown('pl')).toContain('plik grafu zmienił się')
    expect(shown('en')).not.toContain('engine text')
  })
})
