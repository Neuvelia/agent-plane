import { execFileSync, spawn } from 'node:child_process'
import type { ChildProcess, SpawnOptions } from 'node:child_process'
import { EventEmitter } from 'node:events'
import { chmodSync, existsSync, mkdtempSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { parseCatalogue } from '../electron/agents.cjs'
import type { AgentConfig } from '../electron/agents.cjs'
import { createAgentSettings } from '../electron/agentSettings.cjs'
import { agentEnvNames, sidecarPlan } from '../electron/agentSidecar.cjs'
import { createLoginShell, parseOutput } from '../electron/loginShell.cjs'
import type { LoginShellDeps } from '../electron/loginShell.cjs'
import type { RecordingPreference } from '../electron/recording.cjs'

// F2.14a, ADR-0080: agent environment names main's own environment lacks are read from the login shell.
const catalogue = parseCatalogue(readFileSync(join(__dirname, 'fixtures', 'adapters-catalogue.json'), 'utf8'))!
const SHELL_MARKER = 'sk-shell-marker-51d0a9'
const MAIN_MARKER = 'sk-main-marker-8e27b4'
const OFF: RecordingPreference = { enabled: false, redactEnv: [], diffs: false }
const CLAUDE: AgentConfig = { adapters: { claude: { path: '/opt/claude' } } }
const posix = process.platform !== 'win32'

/**
 * A fake login shell named `zsh`: prints noise, exports the given variables,
 * then runs the real /bin/sh with main's `-c SCRIPT ARG0 ARGS...` after
 * dropping `-l -i`, prints more noise and keeps the script's exit status.
 * `body` replaces that whole flow when given.
 */
function fakeShell(opts: { exports?: Record<string, string>; body?: string } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'ap-login-shell-'))
  const file = join(dir, 'zsh')
  const exports = Object.entries(opts.exports ?? {})
    .map(([name, value]) => `export ${name}='${value}'`)
    .join('\n')
  const body = opts.body ?? `echo "Last login: noise before"\nprintf 'prompt%%s\\0 ' x\n${exports}\nshift 2\n/bin/sh "$@"\nstatus=$?\necho "noise after the dump"\nexit $status`
  writeFileSync(file, `#!/bin/sh\n${body}\n`)
  chmodSync(file, 0o755)
  return { dir, file }
}

type Spawn = NonNullable<LoginShellDeps['spawn']>

/** The real spawn, counting starts and recording argv (no values are passed in argv). */
function countingSpawn() {
  const calls: string[][] = []
  const fn: Spawn = (command: string, args: string[], options: SpawnOptions) => {
    calls.push([command, ...args])
    return spawn(command, args, options)
  }
  return { calls, fn }
}

function loginShell(env: Record<string, string>, extra: Partial<LoginShellDeps> = {}) {
  return createLoginShell({ platform: 'linux', env, ...extra })
}

/** What main does at a sidecar start: resolve the names, then plan with the shell's values. */
async function start(config: AgentConfig, env: Record<string, string>, shell = loginShell(env)) {
  const names = agentEnvNames(catalogue, config, env)
  await shell.resolve(names)
  const plan = sidecarPlan({ catalogue, config, env, recording: OFF, exclude: new Set(), login: shell.valuesFor(names) })
  return { plan, shell }
}

function settingsView(env: Record<string, string>, shell: ReturnType<typeof loginShell>, config: AgentConfig) {
  const dir = mkdtempSync(join(tmpdir(), 'ap-login-settings-'))
  const file = join(dir, 'agents.json')
  writeFileSync(file, JSON.stringify({ version: 1, ...config }))
  const s = createAgentSettings(file, { env, loginShell: shell, pickBinary: async () => ({ canceled: true, filePaths: [] }) })
  s.setCatalogue(catalogue)
  return { view: s.view(), dir }
}

const redacted = (args: string[]) => args.filter((_, i) => i > 0 && args[i - 1] === '--redact-env')
const claudeEnv = (view: ReturnType<typeof settingsView>['view']) => view.adapters.find((r) => r.id === 'claude')!.env

/** Whether pid is gone or a zombie: polled with a bound, since SIGKILL delivery is asynchronous. */
async function gone(pid: number) {
  for (let i = 0; i < 100; i++) {
    let state = ''
    try {
      state = execFileSync('ps', ['-o', 'stat=', '-p', String(pid)], { encoding: 'utf8' }).trim()
    } catch {
      return true // ps exits 1 when there is no such process
    }
    if (state === '' || state.startsWith('Z')) return true
    await new Promise((r) => setTimeout(r, 20))
  }
  return false
}

describe.runIf(posix)('login shell environment (F2.14a, ADR-0080)', () => {
  it('[F2.14a-AC1] a key set only in the login shell reaches the sidecar, is redacted and reads set', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const { plan, shell } = await start(CLAUDE, env)
    expect(plan.env.ANTHROPIC_API_KEY).toBe(SHELL_MARKER)
    expect(redacted(plan.args)).toEqual(['ANTHROPIC_API_KEY'])
    expect(claudeEnv(settingsView(env, shell, CLAUDE).view)).toEqual([
      { name: 'ANTHROPIC_API_KEY', set: true },
      { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false },
    ])
  })

  it('[F2.14a-AC2] the app environment wins over the login shell', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER, HOME: '/from/shell' } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file, HOME: '/from/app' }
    const config: AgentConfig = { adapters: { claude: { path: '/opt/claude', env: ['HOME', 'ONLY_SHELL'] } } }
    const spawned = countingSpawn()
    const { plan } = await start(config, env, loginShell(env, { spawn: spawned.fn }))
    expect(plan.env.HOME).toBe('/from/app')
    expect(plan.env.ANTHROPIC_API_KEY).toBe(SHELL_MARKER)
    // Only the names the app lacks are asked for.
    expect(spawned.calls).toHaveLength(1)
    expect(spawned.calls[0]!.slice(-3)).toEqual(['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN', 'ONLY_SHELL'])
  })

  it('[F2.14a-AC2] no login shell starts when the app environment already has every needed name', async () => {
    const env = { PATH: '/usr/bin:/bin', SHELL: '/bin/zsh', ANTHROPIC_API_KEY: MAIN_MARKER, CLAUDE_CODE_OAUTH_TOKEN: `${MAIN_MARKER}-token` }
    const spawned = countingSpawn()
    const { plan } = await start(CLAUDE, env, loginShell(env, { spawn: spawned.fn }))
    expect(spawned.calls).toHaveLength(0)
    expect(plan.env.ANTHROPIC_API_KEY).toBe(MAIN_MARKER)
  })

  it('[F2.14a-AC2] the shell is asked once per name in an app run, not at every sidecar start', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const spawned = countingSpawn()
    const shell = loginShell(env, { spawn: spawned.fn })
    await start(CLAUDE, env, shell)
    const again = await start(CLAUDE, env, shell)
    expect(spawned.calls).toHaveLength(1)
    expect(again.plan.env.ANTHROPIC_API_KEY).toBe(SHELL_MARKER)
  })

  it('[F2.14a-AC3] unrelated variables and the keys of unconfigured adapters are discarded', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER, XAI_API_KEY: `${SHELL_MARKER}-xai`, UNRELATED: `${SHELL_MARKER}-other` } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const spawned = countingSpawn()
    const { plan, shell } = await start(CLAUDE, env, loginShell(env, { spawn: spawned.fn }))
    expect(spawned.calls[0]!.slice(-2)).toEqual(['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'])
    expect(shell.valuesFor(['ANTHROPIC_API_KEY', 'XAI_API_KEY', 'UNRELATED'])).toEqual({ ANTHROPIC_API_KEY: SHELL_MARKER })
    expect(plan.env.XAI_API_KEY).toBeUndefined()
    expect(plan.env.UNRELATED).toBeUndefined()
  })

  it('[F2.14a-AC3] a shell value of an adapter serve refused (exit 2 fallback) is not delivered', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER, EXTRA_NAME: `${SHELL_MARKER}-extra` } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const config: AgentConfig = { adapters: { claude: { path: '/opt/claude', env: ['EXTRA_NAME'] } } }
    const shell = loginShell(env)
    const names = agentEnvNames(catalogue, config, env)
    await shell.resolve(names)
    const plan = sidecarPlan({ catalogue, config, env, recording: OFF, exclude: new Set(['claude']), login: shell.valuesFor(names) })
    expect(plan.env.ANTHROPIC_API_KEY).toBeUndefined()
    expect(plan.env.EXTRA_NAME).toBeUndefined()
    expect(redacted(plan.args)).toEqual([])
  })

  it('[F2.14a-AC4] output of startup files before and after the markers is ignored', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: 'value with spaces = and \\n escapes' } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const { plan } = await start(CLAUDE, env)
    expect(plan.env.ANTHROPIC_API_KEY).toBe('value with spaces = and \\n escapes')
  })

  it('[F2.14a-AC4] only the text between two marker tokens is parsed, and a malformed body is unreadable', () => {
    const m = 'agentplane-abc'
    expect(parseOutput(`noise \0 still noise\n${m}\0A\0one\n\0B\0\n\0${m}\0trailing ${m}`, m, ['A', 'B'])).toEqual(new Map([['A', 'one'], ['B', '']]))
    expect(parseOutput(`${m}\0A\0one\n\0`, m, ['A'])).toBeNull()
    expect(parseOutput(`${m}\0A\0one\n\0UNASKED\0x\n\0${m}\0`, m, ['A'])).toBeNull()
    expect(parseOutput(`${m}\0A\0one\0${m}\0`, m, ['A'])).toBeNull()
    expect(parseOutput('A\0one\n\0', m, ['A'])).toBeNull()
  })

  it('[F2.14a-AC4] a value whose UTF-8 character is split across two output chunks is read intact', async () => {
    const value = 'klucz-źdźbło-🔑'
    const fake: Spawn = (_command, args) => {
      const child = Object.assign(new EventEmitter(), { pid: 0, stdout: Object.assign(new EventEmitter(), { destroy() {} }) })
      const marker = args[args.indexOf('agentplane-env') + 1]!
      const out = Buffer.from(`noise\n${marker}\0ANTHROPIC_API_KEY\0${value}\n\0${marker}\0`, 'utf8')
      const cut = out.indexOf(Buffer.from('🔑')) + 2
      setImmediate(() => {
        child.stdout.emit('data', out.subarray(0, cut))
        child.stdout.emit('data', out.subarray(cut))
        child.emit('exit', 0)
        child.emit('close')
      })
      return child as unknown as ChildProcess
    }
    const env = { PATH: '/usr/bin:/bin', SHELL: '/bin/zsh' }
    const { plan, shell } = await start(CLAUDE, env, loginShell(env, { spawn: fake }))
    expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: true, reason: null })
    expect(plan.env.ANTHROPIC_API_KEY).toBe(value)
  })

  it('[F2.14a-AC5] output over 256 KiB is unreadable and the shell process group is killed', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ap-login-flood-'))
    const sh = fakeShell({ body: `echo $$ > '${dir}/shell'\nwhile :; do printf '%01024d\\n' 0; done` })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const shell = loginShell(env, { timeoutMs: 20000 })
    const { plan } = await start(CLAUDE, env, shell)
    expect(plan.env.ANTHROPIC_API_KEY).toBeUndefined()
    expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: false, reason: 'unreadable' })
    expect(await gone(Number(readFileSync(join(dir, 'shell'), 'utf8')))).toBe(true)
  })

  it('[F2.14a-AC5] a shell that does not finish is killed with its process group and the name reads not set: timed_out', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'ap-login-pids-'))
    const sh = fakeShell({ body: `sleep 30 &\necho $! > '${dir}/child'\necho $$ > '${dir}/shell'\nwait` })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const shell = loginShell(env, { timeoutMs: 400 })
    const { plan } = await start(CLAUDE, env, shell)
    expect(plan.env.ANTHROPIC_API_KEY).toBeUndefined()
    expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: false, reason: 'timed_out' })
    expect(claudeEnv(settingsView(env, shell, CLAUDE).view)).toEqual([
      { name: 'ANTHROPIC_API_KEY', set: false, reason: 'timed_out' },
      { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false, reason: 'timed_out' },
    ])
    for (const pidFile of ['shell', 'child']) expect(await gone(Number(readFileSync(join(dir, pidFile), 'utf8')))).toBe(true)
  })

  it('[F2.14a-AC5] no SHELL, a relative SHELL or an unsupported shell runs nothing and gives its reason', async () => {
    const fish = join(fakeShell().dir, 'fish')
    for (const [shellPath, reason] of [[undefined, 'no_shell'], ['zsh', 'no_shell'], [fish, 'unsupported_shell']] as const) {
      const env: Record<string, string> = { PATH: '/usr/bin:/bin', ...(shellPath ? { SHELL: shellPath } : {}) }
      const spawned = countingSpawn()
      const shell = loginShell(env, { spawn: spawned.fn })
      await start(CLAUDE, env, shell)
      expect(spawned.calls).toHaveLength(0)
      expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: false, reason })
    }
  })

  it('[F2.14a-AC5] a non-zero exit, a missing binary or output without markers gives its reason and the sidecar still plans', async () => {
    const cases = [
      [fakeShell({ body: `export ANTHROPIC_API_KEY='${SHELL_MARKER}'\nexit 3` }).file, 'exit_failed'],
      [join(mkdtempSync(join(tmpdir(), 'ap-login-none-')), 'bash'), 'exit_failed'],
      [fakeShell({ body: `echo "ANTHROPIC_API_KEY=${SHELL_MARKER}"` }).file, 'unreadable'],
    ] as const
    for (const [file, reason] of cases) {
      const env = { PATH: '/usr/bin:/bin', SHELL: file }
      const { plan, shell } = await start(CLAUDE, env)
      expect(plan.env.ANTHROPIC_API_KEY).toBeUndefined()
      expect(plan.args).toEqual(['--claude-bin', '/opt/claude'])
      expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: false, reason })
    }
  })

  it('[F2.14a-AC5] the login shell is not read on another platform', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const spawned = countingSpawn()
    const shell = createLoginShell({ platform: 'win32', env, spawn: spawned.fn })
    await start(CLAUDE, env, shell)
    expect(spawned.calls).toHaveLength(0)
    expect(shell.lookup('ANTHROPIC_API_KEY')).toEqual({ set: false, reason: null })
  })

  it('[F2.14a-AC6] no shell value reaches the bridge view, agents.json, the argv or the files main wrote', async () => {
    const sh = fakeShell({ exports: { ANTHROPIC_API_KEY: SHELL_MARKER, EXTRA_NAME: `${SHELL_MARKER}-extra` } })
    const env = { PATH: '/usr/bin:/bin', SHELL: sh.file }
    const config: AgentConfig = { adapters: { claude: { path: '/opt/claude', env: ['EXTRA_NAME'] } } }
    const spawned = countingSpawn()
    const { plan, shell } = await start(config, env, loginShell(env, { spawn: spawned.fn }))
    const { view, dir } = settingsView(env, shell, config)
    expect(JSON.stringify(view)).not.toContain(SHELL_MARKER)
    expect(JSON.stringify(plan.args)).not.toContain(SHELL_MARKER)
    expect(JSON.stringify(spawned.calls)).not.toContain(SHELL_MARKER)
    expect(JSON.stringify(shell.lookup('ANTHROPIC_API_KEY'))).not.toContain(SHELL_MARKER)
    for (const name of readdirSync(dir)) expect(readFileSync(join(dir, name), 'utf8')).not.toContain(SHELL_MARKER)
    expect(claudeEnv(view)).toEqual([
      { name: 'ANTHROPIC_API_KEY', set: true },
      { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false },
      { name: 'EXTRA_NAME', set: true },
    ])
    expect(existsSync(join(dir, 'agents.json'))).toBe(true)
  })
})
