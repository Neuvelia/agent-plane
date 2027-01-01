import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import recorded from './fixtures/capabilities-linux.json'
import { checkCapabilities, getCapabilities, markWelcomeDone, reasonKey, rowText, rowTone, welcomeDone, WELCOME_KEY, type CapabilityTool } from '../src/capabilities'
import { en } from '../src/i18n/en'

// The closed sets of internal/capability (F2.11 requirements 2 and 5).
const STATUSES = ['available', 'missing', 'not_configured', 'unsupported_platform', 'unsupported_version', 'detected_no_adapter', 'error']
const REASONS = ['no_binary_configured', 'not_executable', 'probe_failed', 'probe_timeout', 'output_too_large', 'unrecognized_version', 'missing_required_flags', 'platform_not_supported', 'developer_tools_missing', 'found_on_path', 'no_write_limit', 'no_network_limit', 'no_credential_limit', 'localhost_unavailable']
const tool = (t: Partial<CapabilityTool>): CapabilityTool => ({ id: 'git', kind: 'tool', status: 'available', version: '', reason: '', ...t })

describe('capability rows', () => {
  it('every status and reason has text', () => {
    for (const s of STATUSES) expect(en[`cap.status.${s}` as keyof typeof en], s).toBeTruthy()
    for (const r of REASONS) {
      const k = reasonKey(r)
      expect(k, r).toBeDefined()
      expect(en[k!], r).toBeTruthy()
    }
    for (const id of ['git', 'codex', 'claude', 'cursor-agent', 'gemini', 'grok', 'copilot', 'opencode', 'shell', 'docker', 'check_confinement']) expect(en[`cap.tool.${id}` as keyof typeof en], id).toBeTruthy()
  })

  it('maps the agent CLI and Codex states the owner decision names', () => {
    expect(rowText(tool({ id: 'claude', kind: 'agent_cli', status: 'detected_no_adapter' }))).toMatchObject({ glyph: 'about', meaning: 'cap.meaning.cli.found', still: 'cap.still.cli' })
    expect(rowText(tool({ id: 'gemini', kind: 'agent_cli', status: 'missing' }))).toMatchObject({ glyph: 'error', meaning: 'cap.meaning.cli.missing' })
    expect(rowText(tool({ id: 'codex', kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })).meaning).toBe('cap.meaning.codex.foundOnPath')
    expect(rowText(tool({ id: 'codex', kind: 'agent_adapter', status: 'not_configured', reason: 'no_binary_configured' })).meaning).toBe('cap.meaning.codex.notConfigured')
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', meaning: 'cap.meaning.claude.available' })
    // serve reports claude as agent_cli without --claude-bin; Settings, Agents shows that row as not configured (F2.14).
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })).meaning).toBe('cap.meaning.claude.foundOnPath')
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'not_configured', reason: 'no_binary_configured' })).meaning).toBe('cap.meaning.claude.notConfigured')
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'missing' })).meaning).toBe('cap.meaning.claude.missing')
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'unsupported_version' })).meaning).toBe('cap.meaning.claude.version')
    expect(rowText(tool({ id: 'claude', kind: 'agent_adapter', status: 'unsupported_platform' })).meaning).toBe('cap.meaning.claude.platform')
    expect(rowText(tool({ id: 'gemini', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', meaning: 'cap.meaning.gemini.available' })
    expect(rowText(tool({ id: 'gemini', kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })).meaning).toBe('cap.meaning.gemini.foundOnPath')
    expect(rowText(tool({ id: 'grok', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', meaning: 'cap.meaning.grok.available' })
    expect(rowText(tool({ id: 'grok', kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })).meaning).toBe('cap.meaning.grok.foundOnPath')
    expect(rowText(tool({ id: 'grok', kind: 'agent_adapter', status: 'unsupported_version' })).meaning).toBe('cap.meaning.grok.version')
    expect(rowText(tool({ id: 'grok', kind: 'agent_cli', status: 'detected_no_adapter' })).meaning).toBe('cap.meaning.cli.found')
    expect(rowText(tool({ id: 'copilot', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', name: { key: 'cap.tool.copilot' }, meaning: 'cap.meaning.copilot.available' })
    expect(rowText(tool({ id: 'copilot', kind: 'agent_adapter', status: 'not_configured', reason: 'no_binary_configured' })).meaning).toBe('cap.meaning.copilot.notConfigured')
    expect(rowText(tool({ id: 'copilot', kind: 'agent_adapter', status: 'unsupported_version' })).meaning).toBe('cap.meaning.copilot.version')
    expect(rowText(tool({ id: 'opencode', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', meaning: 'cap.meaning.opencode.available' })
    expect(rowText(tool({ id: 'opencode', kind: 'agent_adapter', status: 'unsupported_version' })).meaning).toBe('cap.meaning.opencode.version')
    expect(rowText(tool({ id: 'opencode', kind: 'agent_cli', status: 'detected_no_adapter' })).meaning).toBe('cap.meaning.cli.found')
    expect(rowText(tool({ status: 'missing', reason: 'developer_tools_missing' })).meaning).toBe('cap.meaning.git.devtools')
    expect(rowText(tool({ status: 'available' })).still).toBeUndefined()
  })

  it('maps the cursor-agent adapter row and names it Cursor CLI (F1.2d)', () => {
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_cli', status: 'detected_no_adapter' }))).toMatchObject({ glyph: 'about', meaning: 'cap.meaning.cli.found', still: 'cap.still.cli' })
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'available' }))).toMatchObject({ glyph: 'ok', meaning: 'cap.meaning.cursor-agent.available' })
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'not_configured', reason: 'found_on_path' })).meaning).toBe('cap.meaning.cursor-agent.foundOnPath')
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'not_configured', reason: 'no_binary_configured' })).meaning).toBe('cap.meaning.cursor-agent.notConfigured')
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'missing' })).meaning).toBe('cap.meaning.cursor-agent.missing')
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'unsupported_version' })).meaning).toBe('cap.meaning.cursor-agent.version')
    expect(rowText(tool({ id: 'cursor-agent', kind: 'agent_adapter', status: 'unsupported_platform' })).meaning).toBe('cap.meaning.cursor-agent.platform')
    expect(en['cap.tool.cursor-agent']).toBe('Cursor CLI')
    for (const [key, text] of Object.entries(en)) if (key.startsWith('cap.meaning.cursor-agent.')) expect(text, key).not.toContain('Cursor Agent')
  })

  it('maps the shell and optional Docker rows (#188)', () => {
    expect(rowText(tool({ id: 'shell', kind: 'tool', status: 'available' }))).toMatchObject({ meaning: 'cap.meaning.shell.available' })
    expect(rowText(tool({ id: 'shell', kind: 'tool', status: 'missing' })).meaning).toBe('cap.meaning.shell.missing')
    expect(rowText(tool({ id: 'shell', kind: 'tool', status: 'unsupported_platform', reason: 'platform_not_supported' })).meaning).toBe('cap.meaning.shell.platform')
    expect(rowText(tool({ id: 'shell', kind: 'tool', status: 'error', reason: 'not_executable' })).still).toBe('cap.still.noShell')
    expect(rowText(tool({ id: 'docker', kind: 'tool', status: 'available' })).meaning).toBe('cap.meaning.docker.available')
    expect(rowText(tool({ id: 'docker', kind: 'tool', status: 'missing' }))).toMatchObject({ meaning: 'cap.meaning.docker.missing' })
  })

  it('shows an unknown status, reason or id verbatim and never as available', () => {
    const r = rowText(tool({ id: 'newcli', kind: 'agent_cli', status: 'quantum', reason: 'later' }))
    expect(r).toMatchObject({ name: { raw: 'newcli' }, status: { raw: 'quantum' }, glyph: 'help', known: false, meaning: 'cap.meaning.unknown' })
    expect(reasonKey('later')).toBeUndefined()
  })
})

describe('capability requests', () => {
  afterEach(() => vi.unstubAllGlobals())
  const bridge = (request: () => Promise<unknown>) => vi.stubGlobal('window', { tarmind: { request } })

  it('accepts a report, sends the check with an empty object', async () => {
    const request = vi.fn(async () => ({ status: 200, body: recorded }))
    bridge(request)
    expect((await getCapabilities()).kind).toBe('ok')
    expect((await checkCapabilities()).kind).toBe('ok')
    expect(request.mock.calls).toEqual([['GET', '/capabilities', undefined], ['POST', '/capabilities/check', {}]])
  })
  it('[F1.1-AC3] accepts the capability members of an adapter row and leaves an absent one unknown', async () => {
    const row = tool({ id: 'codex', kind: 'agent_adapter', streaming: true, structured_output: true, usage_reporting: false })
    bridge(async () => ({ status: 200, body: { ...recorded, tools: [row, tool({ id: 'claude', kind: 'agent_adapter' })] } }))
    const result = await getCapabilities()
    expect(result.kind === 'ok' && result.report.tools.map((t) => [t.streaming, t.structured_output, t.usage_reporting])).toEqual([[true, true, false], [undefined, undefined, undefined]])
  })
  it('a non-200 answer or a body that is not a report is a failure, never an empty list', async () => {
    bridge(async () => ({ status: 503, body: { error: { code: 'capabilities_unavailable' } } }))
    expect(await getCapabilities()).toEqual({ kind: 'failed', status: 503 })
    bridge(async () => ({ status: 200, body: { version: 1, tools: 'x' } }))
    expect(await getCapabilities()).toEqual({ kind: 'failed', status: 200 })
  })
  it('a rejected bridge call means the engine is unreachable', async () => {
    bridge(async () => {
      throw new Error('the tarmind sidecar is not running')
    })
    expect(await checkCapabilities()).toEqual({ kind: 'unreachable' })
  })
})

describe('first-run flag', () => {
  it('is unset in empty storage and set after completion', () => {
    const m = new Map<string, string>()
    const s = { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) }
    expect(welcomeDone(s)).toBe(false)
    markWelcomeDone(s)
    expect(m.get(WELCOME_KEY)).toBe('done')
    expect(welcomeDone(s)).toBe(true)
  })
  it('treats throwing or missing storage as not completed, without an error', () => {
    const throwing = {
      getItem: () => {
        throw new Error('denied')
      },
      setItem: () => {
        throw new Error('denied')
      },
    }
    expect(welcomeDone(throwing)).toBe(false)
    expect(() => markWelcomeDone(throwing)).not.toThrow()
    expect(welcomeDone(undefined)).toBe(false)
  })
})

describe('capability row tone (shared by Welcome and Settings, #220 D1)', () => {
  it('never treats an unknown status as available', () => {
    expect(rowTone({ id: 'git', kind: 'tool', status: 'brand_new' })).toBe('off')
  })
  it('warns for a missing tool or agent adapter, but not for an agent CLI without adapter or the optional Docker [F2.5f-AC6]', () => {
    expect(rowTone({ id: 'git', kind: 'tool', status: 'missing' })).toBe('warn')
    expect(rowTone({ id: 'codex', kind: 'agent_adapter', status: 'missing' })).toBe('warn')
    expect(rowTone({ id: 'claude', kind: 'agent_cli', status: 'missing' })).toBe('off')
    expect(rowTone({ id: 'docker', kind: 'tool', status: 'missing' })).toBe('off')
    expect(rowTone({ id: 'codex', kind: 'agent_adapter', status: 'error' })).toBe('bad')
  })
})

describe('no direct network access in the welcome code', () => {
  it('uses only the preload bridge', () => {
    for (const f of ['capabilities.ts', 'welcome.tsx', 'setup.ts', 'setupAgents.ts', 'setupAgentsStep.tsx', 'setupSteps.tsx', 'settings/useEngineReport.ts']) {
      const text = readFileSync(join(__dirname, '..', 'src', f), 'utf8')
      expect(text, f).not.toMatch(/\bfetch\(|XMLHttpRequest|WebSocket|EventSource/)
    }
  })
})
