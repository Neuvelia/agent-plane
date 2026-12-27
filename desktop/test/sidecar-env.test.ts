import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { catalogueNames, KNOWN_PROVIDER_ENV, parseCatalogue } from '../electron/agents.cjs'
import type { AgentConfig } from '../electron/agents.cjs'
import { activeRuns, createRestartGate, sidecarPlan, startWithFallback } from '../electron/agentSidecar.cjs'
import type { SidecarPlan } from '../electron/agentSidecar.cjs'
import type { RecordingPreference } from '../electron/recording.cjs'
import { absPath } from './absPath'

// Recorded from `agentplane adapters --json`: the table and its provider names come from the engine.
const catalogue = parseCatalogue(readFileSync(join(__dirname, 'fixtures', 'adapters-catalogue.json'), 'utf8'))!
const MARKER = 'sk-marker-7f3c1e'
const OFF: RecordingPreference = { enabled: false, redactEnv: [], diffs: false }

// Every catalogue key is set in main's environment, each to a value carrying the marker.
const mainEnv = (): Record<string, string> => ({
  PATH: '/usr/bin',
  HOME: '/home/someone',
  ANTHROPIC_API_KEY: `${MARKER}-anthropic`,
  CLAUDE_CODE_OAUTH_TOKEN: `${MARKER}-claude-account`,
  CURSOR_API_KEY: `${MARKER}-cursor`,
  GEMINI_API_KEY: `${MARKER}-gemini`,
  XAI_API_KEY: `${MARKER}-xai`,
  COPILOT_GITHUB_TOKEN: `${MARKER}-copilot`,
  GH_TOKEN: `${MARKER}-gh`,
})

function plan(config: AgentConfig, opts: { env?: Record<string, string>; recording?: RecordingPreference; exclude?: string[] } = {}) {
  return sidecarPlan({ catalogue, config, env: opts.env ?? mainEnv(), recording: opts.recording ?? OFF, exclude: new Set(opts.exclude ?? []) })
}

const redacted = (args: string[]) => args.filter((_, i) => i > 0 && args[i - 1] === '--redact-env')

describe('sidecar environment and redaction (ADR-0062 decisions 4 to 6)', () => {
  it('[F2.14-AC4] drops every catalogue name when no adapter is configured, and keeps the rest', () => {
    const p = plan({ adapters: {} })
    expect(p.env).toEqual({ PATH: '/usr/bin', HOME: '/home/someone' })
    expect(p.args).toEqual([])
    expect(p.configured).toEqual([])
  })

  it('[F2.14-AC4] [F1.2b-AC14] keeps and redacts the provider names of a configured adapter only, the Claude account token like the API key', () => {
    const p = plan({ adapters: { claude: { path: '/opt/claude' }, copilot: { env: ['EXTRA'] } } })
    const claudeEnv = { ANTHROPIC_API_KEY: `${MARKER}-anthropic`, CLAUDE_CODE_OAUTH_TOKEN: `${MARKER}-claude-account` }
    expect(p.env).toEqual({ PATH: '/usr/bin', HOME: '/home/someone', ...claudeEnv })
    expect(p.args).toEqual(['--claude-bin', '/opt/claude', '--redact-env', 'ANTHROPIC_API_KEY', '--redact-env', 'CLAUDE_CODE_OAUTH_TOKEN'])
  })

  it('[F2.14-AC4] extra names are redacted when set and never removed, even for an unconfigured adapter', () => {
    const p = plan({ adapters: { codex: { path: '/opt/codex', env: ['HOME', 'NOT_SET'] }, gemini: { env: ['PATH'] } } })
    expect(p.env.HOME).toBe('/home/someone')
    expect(p.env.PATH).toBe('/usr/bin')
    expect(redacted(p.args)).toEqual(['HOME'])
  })

  it('[F2.14-AC4] an extra name that is a catalogue name is delivered only while its adapter is configured', () => {
    const p = plan({ adapters: { opencode: { path: '/opt/oc', model: 'xai/grok', env: ['XAI_API_KEY'] } } })
    expect(p.env.XAI_API_KEY).toBe(`${MARKER}-xai`)
    expect(p.env.ANTHROPIC_API_KEY).toBeUndefined()
    expect(p.args).toEqual(['--opencode-bin', '/opt/oc', '--opencode-model', 'xai/grok', '--redact-env', 'XAI_API_KEY'])
  })

  it('[F2.14-AC4] an unset provider name is neither delivered nor passed to --redact-env', () => {
    const env = mainEnv()
    delete env.GH_TOKEN
    const p = plan({ adapters: { copilot: { path: '/opt/copilot' } } }, { env })
    expect(redacted(p.args)).toEqual(['COPILOT_GITHUB_TOKEN'])
    expect('GH_TOKEN' in p.env).toBe(false)
  })

  it('[F2.14-AC4] a name in the recording list is passed once, and one the sidecar lost is reported missing', () => {
    const shared = plan({ adapters: { claude: { path: '/opt/claude' } } }, { recording: { enabled: true, redactEnv: ['ANTHROPIC_API_KEY'], diffs: false } })
    expect(redacted(shared.args)).toEqual(['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'])
    expect(shared.recording).toEqual({ recording: true, diffs: false, shellLogs: false, missing: [] })
    const lost = plan({ adapters: {} }, { recording: { enabled: true, redactEnv: ['GEMINI_API_KEY'], diffs: false } })
    expect(redacted(lost.args)).toEqual([])
    expect(lost.recording).toEqual({ recording: false, diffs: false, shellLogs: false, missing: ['GEMINI_API_KEY'] })
  })

  it('keeps full Shell logs under the recording rule: on with every name set, off when the sidecar lost one (F3.5 criterion 15)', () => {
    const kept = plan({ adapters: {} }, { recording: { enabled: false, redactEnv: [], diffs: false, shellLogs: true } })
    expect(kept.args).toContain('--keep-shell-logs')
    expect(kept.recording).toEqual({ recording: false, diffs: false, shellLogs: true, missing: [] })
    const lost = plan({ adapters: {} }, { recording: { enabled: false, redactEnv: ['GEMINI_API_KEY'], diffs: false, shellLogs: true } })
    expect(lost.args).not.toContain('--keep-shell-logs')
    expect(lost.recording).toEqual({ recording: false, diffs: false, shellLogs: false, missing: ['GEMINI_API_KEY'] })
  })

  it('[F2.14-AC4] no marker value appears in the arguments', () => {
    const all: AgentConfig['adapters'] = Object.fromEntries(catalogue.map((r) => [r.id, { path: `/opt/${r.id}`, env: ['HOME'] }]))
    all.opencode = { path: '/opt/opencode', model: 'anthropic/claude', env: ['ANTHROPIC_API_KEY'] }
    const p = plan({ adapters: all })
    expect(JSON.stringify(p.args)).not.toContain(MARKER)
    expect(new Set(redacted(p.args)).size).toBe(redacted(p.args).length)
  })

  it('[F2.14-AC4] without the engine table no adapter is passed and every known catalogue name is removed', () => {
    const p = sidecarPlan({ catalogue: null, config: { adapters: { claude: { path: '/opt/claude' } } }, env: mainEnv(), recording: OFF, exclude: new Set() })
    expect(p.args).toEqual([])
    expect(p.configured).toEqual([])
    expect(p.env).toEqual({ PATH: '/usr/bin', HOME: '/home/someone' })
    expect(JSON.stringify(p.env)).not.toContain(MARKER)
  })

  it('[F2.14-AC4] without the engine table the plan equals one with the table and no adapter configured', () => {
    const recording: RecordingPreference = { enabled: true, redactEnv: ['ANTHROPIC_API_KEY', 'HOME'], diffs: false }
    const config: AgentConfig = { adapters: { claude: { path: '/opt/claude', env: ['HOME'] } } }
    const failed = sidecarPlan({ catalogue: null, config, env: mainEnv(), recording, exclude: new Set() })
    const unconfigured = plan({ adapters: {} }, { recording })
    expect(failed).toEqual(unconfigured)
    expect(redacted(failed.args)).toEqual(['HOME'])
    expect(failed.recording.missing).toEqual(['ANTHROPIC_API_KEY'])
  })

  it('[F2.14-AC4] the known catalogue names are exactly the names of the recorded engine table', () => {
    expect([...KNOWN_PROVIDER_ENV].sort()).toEqual(catalogueNames(catalogue).sort())
  })

  it('with the engine table, only its names are removed, not the known list', () => {
    const table = catalogue.filter((row) => row.id !== 'claude')
    const p = sidecarPlan({ catalogue: table, config: { adapters: {} }, env: mainEnv(), recording: OFF, exclude: new Set() })
    expect(p.env).toEqual({ PATH: '/usr/bin', HOME: '/home/someone', ANTHROPIC_API_KEY: `${MARKER}-anthropic`, CLAUDE_CODE_OAUTH_TOKEN: `${MARKER}-claude-account` })
  })

  it('the OpenCode model is passed only with its binary', () => {
    expect(plan({ adapters: { opencode: { model: 'a/b' } } }).args).toEqual([])
    expect(plan({ adapters: { opencode: { path: '/opt/oc' } } }).args).toEqual(['--opencode-bin', '/opt/oc'])
  })
})

describe('AGENTPLANE_CODEX_BIN fallback (F2.14 requirement 5)', () => {
  it('[F2.14-AC7] with only AGENTPLANE_CODEX_BIN set, Codex is registered from it as the deprecated source', () => {
    const p = plan({ adapters: {} }, { env: { AGENTPLANE_CODEX_BIN: absPath('/env/codex') } })
    expect(p.args).toEqual(['--codex-bin', absPath('/env/codex')])
    expect(p.configured).toEqual([{ id: 'codex', source: 'env_fallback', hasOption: false }])
  })

  it('[F2.14-AC7] with only a chosen path, Codex runs from Settings alone', () => {
    const p = plan({ adapters: { codex: { path: '/chosen/codex' } } }, { env: {} })
    expect(p.args).toEqual(['--codex-bin', '/chosen/codex'])
    expect(p.configured).toEqual([{ id: 'codex', source: 'chosen', hasOption: false }])
  })

  it('[F2.14-AC7] with both, the chosen path wins', () => {
    const p = plan({ adapters: { codex: { path: '/chosen/codex' } } }, { env: { AGENTPLANE_CODEX_BIN: absPath('/env/codex') } })
    expect(p.args).toEqual(['--codex-bin', '/chosen/codex'])
  })

  it('[F2.14-AC7] a relative AGENTPLANE_CODEX_BIN registers nothing', () => {
    expect(plan({ adapters: {} }, { env: { AGENTPLANE_CODEX_BIN: 'codex' } }).args).toEqual([])
  })
})

const usageExit = () => Object.assign(new Error('agentplane serve exited with code 2'), { exitCode: 2 })

describe('serve refuses the agent configuration (F2.14 Failure behavior)', () => {
  const config: AgentConfig = { adapters: { claude: { path: '/opt/claude' }, opencode: { path: '/opt/oc', model: 'bad' } } }
  const planFor = (exclude: Set<string>) => plan(config, { exclude: [...exclude] })

  it('starts again without the adapter whose option serve refused and marks it invalid', async () => {
    const started: string[][] = []
    const start = async (p: SidecarPlan) => {
      started.push(p.configured.map((r) => r.id))
      if (p.args.includes('--opencode-model')) throw usageExit()
    }
    const result = await startWithFallback(planFor, start)
    expect(result.invalid).toEqual(['opencode'])
    expect(started).toEqual([['claude', 'opencode'], ['claude']])
  })

  it('starts without any adapter when no single exclusion helps', async () => {
    const started: string[][] = []
    const start = async (p: SidecarPlan) => {
      started.push(p.configured.map((r) => r.id))
      if (p.configured.length > 0) throw usageExit()
    }
    const result = await startWithFallback(planFor, start)
    expect(result.invalid).toEqual(['claude', 'opencode'])
    expect(started).toEqual([['claude', 'opencode'], ['claude'], ['opencode'], []])
  })

  it('does not retry another failure, or a usage error with no adapter configured', async () => {
    await expect(startWithFallback(planFor, async () => { throw Object.assign(new Error('exit 1'), { exitCode: 1 }) })).rejects.toThrow('exit 1')
    let calls = 0
    const none = () => plan({ adapters: {} })
    await expect(startWithFallback(none, async () => { calls++; throw usageExit() })).rejects.toThrow('code 2')
    expect(calls).toBe(1)
  })
})

describe('restart (ADR-0060 decision 6)', () => {
  const answer = (runs: unknown) => async () => ({ status: 200, body: { runs } })

  it('reads active runs from GET /runs', async () => {
    expect(await activeRuns(answer([{ status: 'succeeded' }, { status: 'interrupted' }]), () => true)).toBe('none')
    expect(await activeRuns(answer([{ status: 'running' }]), () => true)).toBe('active')
    expect(await activeRuns(async () => ({ status: 500, body: null }), () => true)).toBe('unknown')
    expect(await activeRuns(async () => { throw new Error('down') }, () => true)).toBe('unknown')
    expect(await activeRuns(async () => { throw new Error('never asked') }, () => false)).toBe('none')
  })

  it('is refused while runs are active, or when the engine does not answer, and cancels nothing', async () => {
    for (const [state, reason] of [['active', 'runs_active'], ['unknown', 'unknown']] as const) {
      let restarts = 0
      const gate = createRestartGate({ activeRuns: async () => state, restart: async () => void restarts++ })
      expect(await gate.requestRestart()).toEqual({ ok: false, reason })
      expect(restarts).toBe(0)
    }
  })

  it('restarts when no run is active, one restart at a time', async () => {
    let release = () => {}
    let restarts = 0
    const gate = createRestartGate({ activeRuns: async () => 'none', restart: () => new Promise<void>((resolve) => { restarts++; release = resolve }) })
    const first = gate.requestRestart()
    expect(await gate.requestRestart()).toEqual({ ok: false, reason: 'busy' })
    await Promise.resolve()
    release()
    expect(await first).toEqual({ ok: true })
    expect(restarts).toBe(1)
  })

  it('reports a restart whose new engine did not start', async () => {
    const gate = createRestartGate({ activeRuns: async () => 'none', restart: async () => { throw new Error('serve exited') } })
    expect(await gate.requestRestart()).toEqual({ ok: false, reason: 'failed' })
  })

  it('refuses a run start while a restart is pending, without sending it', async () => {
    let release = () => {}
    const gate = createRestartGate({ activeRuns: () => new Promise((resolve) => { release = () => resolve('none') }), restart: async () => {} })
    const restart = gate.requestRestart()
    let sent = 0
    const refused = await gate.startRun(async () => { sent++; return { status: 202, body: { run_id: 'r' } } })
    expect(refused).toMatchObject({ status: 409, body: { error: { code: 'engine_restarting' } } })
    expect(sent).toBe(0)
    release()
    expect(await restart).toEqual({ ok: true })
    expect(await gate.startRun(async () => { sent++; return { status: 202 } })).toEqual({ status: 202 })
    expect(sent).toBe(1)
  })

  it('refuses a restart while a run start is unanswered, even before the run is listed', async () => {
    let answer = () => {}
    let asked = 0
    const gate = createRestartGate({ activeRuns: async () => { asked++; return 'none' }, restart: async () => {} })
    const start = gate.startRun(() => new Promise<{ status: number }>((resolve) => { answer = () => resolve({ status: 202 }) }))
    expect(await gate.requestRestart()).toEqual({ ok: false, reason: 'runs_active' })
    expect(asked).toBe(0)
    answer()
    expect(await start).toEqual({ status: 202 })
    expect(await gate.requestRestart()).toEqual({ ok: true })
  })

  it('a failed run start no longer holds the restart back', async () => {
    const gate = createRestartGate({ activeRuns: async () => 'none', restart: async () => {} })
    await expect(gate.startRun(async () => { throw new Error('sidecar down') })).rejects.toThrow('sidecar down')
    expect(await gate.requestRestart()).toEqual({ ok: true })
  })
})
