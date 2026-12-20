// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from '../src/i18n/context'
import { RepositoriesGroup, shortLabel } from '../src/settings/repositories'
import type { RepositoryAddResult, RepositoryEntry, RepositoryList, RepositoryRemoveResult } from '../src/types'

// Settings -> Repositories (F2.13 slice C) in a DOM, against a stub bridge: every call is
// recorded so the tests can assert that nothing takes a path and no request is made.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const entry = (id: string, status: RepositoryEntry['status'], label = `repo-${id}`): RepositoryEntry => ({ id, label, status, path: `/home/person/src/${label}` })

let root: Root
let host: HTMLDivElement
const bridge = {
  request: vi.fn(),
  repositories: vi.fn<() => Promise<RepositoryList>>(),
  addRepository: vi.fn<() => Promise<RepositoryAddResult>>(),
  removeRepository: vi.fn<(id: string) => Promise<RepositoryRemoveResult>>(),
  recheckRepositories: vi.fn<() => Promise<RepositoryList>>(),
}
beforeEach(() => {
  for (const m of Object.values(bridge)) m.mockReset()
  bridge.repositories.mockResolvedValue({ items: [], notice: null })
  Object.assign(window, { agentplane: bridge })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const mount = async (locale: 'en' | 'pl' = 'en', lost = false) => {
  await act(async () =>
    root.render(
      <I18nProvider locale={locale}>
        <RepositoriesGroup ring={null} onRingEnd={() => undefined} lost={lost} />
      </I18nProvider>,
    ),
  )
}
const q = (testId: string) => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)
const all = (testId: string) => [...host.querySelectorAll<HTMLElement>(`[data-testid="${testId}"]`)]
const click = async (el: HTMLElement | null) => {
  await act(async () => void el!.click())
}
const rows = () => all('repository-status').map((s) => s.closest('.st-row')!)

describe('Repositories section', () => {
  it('reads the list from main when it opens and shows label, path text and a status word [F2.13-AC1]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready', 'agent-plane')], notice: null })
    await mount()
    expect(bridge.repositories).toHaveBeenCalledTimes(1)
    expect(bridge.repositories).toHaveBeenCalledWith()
    expect(rows()).toHaveLength(1)
    expect(rows()[0]!.textContent).toContain('agent-plane')
    expect(rows()[0]!.textContent).toContain('/home/person/src/agent-plane')
    expect(q('repository-status')!.textContent).toContain('Ready')
    expect(q('repositories-empty')).toBeNull()
  })

  it('says what the list is for when it is empty, and offers Add [F2.13-AC1]', async () => {
    await mount()
    expect(q('repositories-empty')!.textContent).toContain('Git repository')
    expect(q('repositories-add')!.textContent).toBe('Add repository…')
  })

  it('Add calls addRepository() with no argument; a ready result is one new row [F2.13-AC1]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: true, entry: entry('a', 'ready', 'agent-plane') })
    await mount()
    await click(q('repositories-add'))
    expect(bridge.addRepository).toHaveBeenCalledTimes(1)
    expect(bridge.addRepository.mock.calls[0]).toEqual([])
    expect(rows()).toHaveLength(1)
    expect(q('repository-status')!.textContent).toContain('Ready')
    expect(q('repositories-failure')).toBeNull()
  })

  it('adding a folder that is already listed keeps one row [F2.13-AC1]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready', 'agent-plane')], notice: null })
    bridge.addRepository.mockResolvedValue({ ok: true, entry: entry('a', 'ready', 'agent-plane') })
    await mount()
    await click(q('repositories-add'))
    expect(rows()).toHaveLength(1)
  })

  it('a cancelled dialog changes nothing and shows no error [F2.13-AC1]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready')], notice: null })
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'cancelled' })
    await mount()
    await click(q('repositories-add'))
    expect(rows()).toHaveLength(1)
    expect(q('repositories-failure')).toBeNull()
  })

  it('shows the reset notice, once, and not after a successful add [F2.13-AC3]', async () => {
    bridge.repositories.mockResolvedValue({ items: [], notice: 'reset' })
    bridge.addRepository.mockResolvedValue({ ok: true, entry: entry('a', 'ready') })
    await mount()
    expect(all('repositories-reset')).toHaveLength(1)
    expect(q('repositories-reset')!.textContent).toBe('The repository list could not be read')
    await click(q('repositories-add'))
    expect(q('repositories-reset')).toBeNull()
  })

  it('a not_saved add is reported in place and is never shown as success [F2.13-AC3]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'not_saved' })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.getAttribute('role')).toBe('alert')
    expect(q('repositories-failure')!.textContent).toContain('Not saved')
    expect(rows()).toHaveLength(0)
  })

  it('a thrown add is a failure, not a success [F2.13-AC3]', async () => {
    bridge.addRepository.mockRejectedValue(new Error('main did not answer'))
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.getAttribute('data-failure')).toBe('failed')
    expect(rows()).toHaveLength(0)
  })

  it('Remove calls removeRepository(id) and the row goes only on ok [F2.13-AC4]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready'), entry('b', 'ready')], notice: null })
    bridge.removeRepository.mockResolvedValueOnce({ ok: false, reason: 'not_saved' }).mockResolvedValueOnce({ ok: true })
    await mount()
    const remove = () => all('repository-remove')[1]!
    await click(remove())
    expect(bridge.removeRepository).toHaveBeenLastCalledWith('b')
    expect(rows()).toHaveLength(2)
    expect(q('repositories-failure')!.getAttribute('data-failure')).toBe('remove_failed')
    await click(remove())
    expect(bridge.removeRepository).toHaveBeenCalledTimes(2)
    expect(rows()).toHaveLength(1)
    expect(rows()[0]!.textContent).toContain('repo-a')
    expect(q('repositories-failure')).toBeNull()
  })

  it('the remove button has an accessible name with the label [F2.13-AC4]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready', 'agent-plane')], notice: null })
    await mount()
    expect(q('repository-remove')!.getAttribute('aria-label')).toBe('Remove agent-plane')
  })

  it('missing and not_accessible rows stay listed with their remedy; Check again shows the returned statuses [F2.13-AC5]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'missing'), entry('b', 'not_accessible'), entry('c', 'unknown')], notice: null })
    bridge.recheckRepositories.mockResolvedValue({ items: [entry('a', 'ready'), entry('b', 'not_accessible'), entry('c', 'no_commit')], notice: null })
    await mount()
    expect(rows()[0]!.textContent).toContain('Choose it again or remove the entry')
    expect(rows()[1]!.textContent).toContain('Fix the permissions or remove the entry')
    await click(q('repositories-check'))
    expect(bridge.recheckRepositories).toHaveBeenCalledTimes(1)
    expect(bridge.recheckRepositories.mock.calls[0]).toEqual([])
    expect(all('repository-status').map((s) => s.getAttribute('data-status'))).toEqual(['ready', 'not_accessible', 'no_commit'])
    expect(rows()[0]!.textContent).not.toContain('Choose it again')
    expect(rows()[2]!.textContent).toContain('first commit')
  })

  it('a thrown Check again keeps the list and says so [F2.13-AC5]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready')], notice: null })
    bridge.recheckRepositories.mockRejectedValue(new Error('no'))
    await mount()
    await click(q('repositories-check'))
    expect(rows()).toHaveLength(1)
    expect(q('repositories-failure')!.getAttribute('data-failure')).toBe('check_failed')
  })

  it('too_many shows its message and adds nothing [F2.13-AC8]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'too_many' })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain('50')
    expect(rows()).toHaveLength(0)
  })

  it('a refused folder is not added and its status and remedy are shown [F2.13-AC8]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'not_repository_root' })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain('Not the repository root')
    expect(q('repositories-failure')!.textContent).toContain('Choose the root folder')
    expect(rows()).toHaveLength(0)
  })

  const ENGINE_MESSAGE = 'the folder is not the root of its Git working tree'

  it('a subfolder refusal names the root folder and shows the engine message as received [F2.13-AC2]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'not_repository_root', rootLabel: 'agent-plane', message: ENGINE_MESSAGE })
    await mount()
    await click(q('repositories-add'))
    const failure = q('repositories-failure')!.textContent
    expect(failure).toContain('Not the repository root')
    expect(failure).toContain('Choose the folder “agent-plane”')
    expect(q('repository-engine-message')!.textContent).toBe(` Engine: ${ENGINE_MESSAGE}`)
    expect(rows()).toHaveLength(0)
    await mount('pl')
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain('Wybierz folder „agent-plane”')
    expect(q('repository-engine-message')!.textContent).toBe(` Silnik: ${ENGINE_MESSAGE}`)
  })

  it('without a root name the subfolder remedy stays generic and no engine line is drawn [F2.13-AC2]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'not_repository_root' })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain('Choose the root folder.')
    expect(q('repository-engine-message')).toBeNull()
  })

  it('the next action clears the root name and message of an earlier refusal [F2.13-AC2]', async () => {
    bridge.addRepository.mockResolvedValueOnce({ ok: false, reason: 'not_repository_root', rootLabel: 'agent-plane', message: ENGINE_MESSAGE })
    bridge.addRepository.mockResolvedValueOnce({ ok: false, reason: 'no_commit' })
    await mount()
    await click(q('repositories-add'))
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).not.toContain('agent-plane')
    expect(q('repository-engine-message')).toBeNull()
  })

  it('another refusal shows its generic remedy and the engine message as received, with no root name [F2.13-AC2]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'no_commit', message: 'the repository has no commit yet' })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain('Make a first commit.')
    expect(q('repository-engine-message')!.textContent).toBe(' Engine: the repository has no commit yet')
  })

  it('a listed entry that is no longer the root names the root folder and the engine message in its row [F2.13-AC5]', async () => {
    const stale = { ...entry('a', 'not_repository_root', 'src'), rootLabel: 'agent-plane', message: ENGINE_MESSAGE }
    bridge.repositories.mockResolvedValue({ items: [stale], notice: null })
    await mount()
    expect(rows()[0]!.textContent).toContain('Choose the folder “agent-plane”')
    expect(rows()[0]!.querySelector('[data-testid="repository-engine-message"]')!.textContent).toContain(ENGINE_MESSAGE)
  })

  it('a root name longer than 128 characters is shortened for display only [F2.13-AC2]', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'not_repository_root', rootLabel: 'r'.repeat(200) })
    await mount()
    await click(q('repositories-add'))
    expect(q('repositories-failure')!.textContent).toContain(`“${'r'.repeat(128)}…”`)
  })

  it('with every entry unknown no row shows ready and no network request is made [F2.13-AC10]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'unknown'), entry('b', 'unknown')], notice: null })
    bridge.recheckRepositories.mockResolvedValue({ items: [entry('a', 'unknown'), entry('b', 'unknown')], notice: null })
    await mount()
    await click(q('repositories-check'))
    expect(all('repository-status').map((s) => s.getAttribute('data-status'))).toEqual(['unknown', 'unknown'])
    expect(host.textContent).not.toContain('Ready')
    expect(bridge.request).not.toHaveBeenCalled()
  })

  it('an unreadable list is an error with Retry, not an empty list', async () => {
    bridge.repositories.mockRejectedValueOnce(new Error('no')).mockResolvedValueOnce({ items: [entry('a', 'ready')], notice: null })
    await mount()
    expect(q('repositories-load-failed')).not.toBeNull()
    expect(q('repositories-empty')).toBeNull()
    await click(q('repositories-reload'))
    expect(rows()).toHaveLength(1)
  })

  it('no bridge call takes an argument other than the entry id [F2.13-AC1]', async () => {
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready')], notice: null })
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'cancelled' })
    bridge.recheckRepositories.mockResolvedValue({ items: [entry('a', 'ready')], notice: null })
    bridge.removeRepository.mockResolvedValue({ ok: true })
    await mount()
    await click(q('repositories-add'))
    await click(q('repositories-check'))
    await click(q('repository-remove'))
    expect(bridge.repositories.mock.calls.every((c) => c.length === 0)).toBe(true)
    expect(bridge.addRepository.mock.calls.every((c) => c.length === 0)).toBe(true)
    expect(bridge.recheckRepositories.mock.calls.every((c) => c.length === 0)).toBe(true)
    expect(bridge.removeRepository.mock.calls).toEqual([['a']])
  })

  it('reads the list again after the engine reconnects (lost true to false) [F2.13-AC5]', async () => {
    bridge.repositories.mockResolvedValueOnce({ items: [entry('a', 'ready')], notice: null }).mockResolvedValueOnce({ items: [entry('a', 'unknown')], notice: null })
    await mount('en', false)
    await mount('en', true)
    expect(bridge.repositories).toHaveBeenCalledTimes(1)
    await mount('en', false)
    expect(bridge.repositories).toHaveBeenCalledTimes(2)
    expect(q('repository-status')!.getAttribute('data-status')).toBe('unknown')
  })

  it('after a failed first read, a successful add reads the whole list from main, not one row [F2.13-AC1]', async () => {
    bridge.repositories.mockRejectedValueOnce(new Error('no')).mockResolvedValueOnce({ items: [entry('a', 'ready'), entry('b', 'ready')], notice: null })
    bridge.addRepository.mockResolvedValue({ ok: true, entry: entry('b', 'ready') })
    await mount()
    expect(q('repositories-load-failed')).not.toBeNull()
    await click(q('repositories-add'))
    expect(bridge.repositories).toHaveBeenCalledTimes(2)
    expect(rows()).toHaveLength(2)
    expect(q('repositories-load-failed')).toBeNull()
  })

  it('a remove that finds nothing re-reads the list and shows no failure [F2.13-AC4]', async () => {
    bridge.repositories.mockResolvedValueOnce({ items: [entry('a', 'ready')], notice: null }).mockResolvedValueOnce({ items: [], notice: null })
    bridge.removeRepository.mockResolvedValue({ ok: false, reason: 'not_found' })
    await mount()
    await click(q('repository-remove'))
    expect(rows()).toHaveLength(0)
    expect(q('repositories-failure')).toBeNull()
  })

  it('two clicks before a render run one action', async () => {
    bridge.addRepository.mockResolvedValue({ ok: false, reason: 'cancelled' })
    await mount()
    await act(async () => {
      q('repositories-add')!.click()
      q('repositories-add')!.click()
    })
    expect(bridge.addRepository).toHaveBeenCalledTimes(1)
  })

  it('shortens a long label for display and keeps the whole label in title [F2.13-AC1]', async () => {
    const label = 'x'.repeat(200)
    expect(shortLabel(label)).toBe(`${'x'.repeat(128)}…`)
    expect(shortLabel('x'.repeat(128))).toBe('x'.repeat(128))
    bridge.repositories.mockResolvedValue({ items: [entry('a', 'ready', label)], notice: null })
    await mount()
    const title = rows()[0]!.querySelector('[title]')!
    expect(title.getAttribute('title')).toBe(label)
    expect(title.textContent).toBe(`${'x'.repeat(128)}…`)
  })

  it('shows every status as text, in English and in Polish', async () => {
    const statuses: RepositoryEntry['status'][] = ['ready', 'missing', 'not_accessible', 'not_git_repository', 'not_repository_root', 'no_commit', 'git_unavailable', 'unknown']
    bridge.repositories.mockResolvedValue({ items: statuses.map((s, i) => entry(`r${i}`, s)), notice: null })
    await mount()
    const en = all('repository-status').map((s) => s.textContent)
    expect(new Set(en).size).toBe(statuses.length)
    expect(en.every((t) => /[A-Za-z]{3}/.test(t ?? ''))).toBe(true)
    await mount('pl')
    expect(q('repositories-add')!.textContent).toBe('Dodaj repozytorium…')
    expect(all('repository-status')[0]!.textContent).toContain('Gotowe')
  })
})
