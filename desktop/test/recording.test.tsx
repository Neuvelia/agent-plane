import { mkdirSync, mkdtempSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { MAX_NAMES, createRecordingSettings, serveFlags } from '../electron/recording.cjs'
import { ThemeProvider } from '../src/theme'
import { Settings, parseNames } from '../src/settings'

function store() {
  const file = join(mkdtempSync(join(tmpdir(), 'ap-recording-')), 'sub', 'recording.json')
  return { file, s: createRecordingSettings(file) }
}

describe('record run values preference (main process)', () => {
  it('is off by default, and stays off for missing or corrupt storage', () => {
    expect(store().s.load()).toEqual({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false })
    for (const bad of ['not json', '{"version":2,"enabled":true,"redactEnv":[]}', '{"version":1,"enabled":"yes","redactEnv":[]}', '{"version":1,"enabled":true,"redactEnv":["A B"]}']) {
      const { s, file } = store()
      mkdirSync(dirname(file), { recursive: true })
      writeFileSync(file, bad)
      expect(s.load(), bad).toEqual({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false })
    }
  })

  it('saves a valid preference with owner-only permissions and reads it back', () => {
    const { s, file } = store()
    expect(s.save({ enabled: true, redactEnv: ['GITHUB_TOKEN', 'GITHUB_TOKEN', '_X1'] })).toEqual({ ok: true, settings: { enabled: true, redactEnv: ['GITHUB_TOKEN', '_X1'], diffs: false, shellLogs: false, resumable: false } })
    expect(s.load()).toEqual({ enabled: true, redactEnv: ['GITHUB_TOKEN', '_X1'], diffs: false, shellLogs: false, resumable: false })
    expect(JSON.parse(readFileSync(file, 'utf8')).version).toBe(1)
    if (process.platform !== 'win32') expect(statSync(file).mode & 0o777).toBe(0o600)
  })

  it('rejects anything but a boolean switch and plain variable names', () => {
    const { s } = store()
    const rejected: unknown[] = [
      null,
      [],
      { enabled: 'true', redactEnv: [] },
      { enabled: true },
      { enabled: true, redactEnv: [], extra: 1 },
      { enabled: true, redactEnv: [], diffs: 'yes' },
      { enabled: true, redactEnv: ['A=B'] },
      { enabled: true, redactEnv: ['--record-values'] },
      { enabled: true, redactEnv: ['1ABC'] },
      { enabled: true, redactEnv: [''] },
      { enabled: true, redactEnv: [7] },
      { enabled: true, redactEnv: Array.from({ length: MAX_NAMES + 1 }, (_, i) => `V${i}`) },
    ]
    for (const input of rejected) expect(s.save(input), JSON.stringify(input)).toMatchObject({ ok: false, code: 'invalid' })
    expect(s.save({ enabled: true, redactEnv: ['A=B'] })).toEqual({ ok: false, code: 'invalid', name: 'A=B' })
    expect(s.load()).toEqual({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, resumable: false })
  })

  it('reports a write failure instead of claiming the setting was saved', () => {
    const dir = mkdtempSync(join(tmpdir(), 'ap-recording-'))
    const blocker = join(dir, 'file')
    writeFileSync(blocker, 'x')
    expect(createRecordingSettings(join(blocker, 'recording.json')).save({ enabled: true, redactEnv: [] })).toEqual({ ok: false, code: 'save_failed' })
  })
})

describe('record file diffs preference (main process, ADR-0026)', () => {
  it('[F2.10-AC3] reads a file saved before the switch existed as diffs off', () => {
    const { s, file } = store()
    mkdirSync(dirname(file), { recursive: true })
    writeFileSync(file, '{"version":1,"enabled":true,"redactEnv":["A"]}')
    expect(s.load()).toEqual({ enabled: true, redactEnv: ['A'], diffs: false, shellLogs: false, resumable: false })
  })

  it('[F2.10-AC3] saves the diffs switch apart from the values switch and reads it back', () => {
    const { s } = store()
    expect(s.save({ enabled: false, redactEnv: ['A'], diffs: true })).toEqual({ ok: true, settings: { enabled: false, redactEnv: ['A'], diffs: true, shellLogs: false, resumable: false } })
    expect(s.load()).toEqual({ enabled: false, redactEnv: ['A'], diffs: true, shellLogs: false, resumable: false })
  })
})

describe('keep full Shell logs preference (main process, ADR-0074, F3.5 criterion 15)', () => {
  it('reads a file saved before the switch existed as Shell logs off', () => {
    const { s, file } = store()
    mkdirSync(dirname(file), { recursive: true })
    writeFileSync(file, '{"version":1,"enabled":false,"redactEnv":["A"],"diffs":true}')
    expect(s.load()).toEqual({ enabled: false, redactEnv: ['A'], diffs: true, shellLogs: false, resumable: false })
  })
  it('saves the Shell logs switch apart from the others and reads it back', () => {
    const { s } = store()
    expect(s.save({ enabled: false, redactEnv: [], diffs: false, shellLogs: true })).toEqual({ ok: true, settings: { enabled: false, redactEnv: [], diffs: false, shellLogs: true, resumable: false } })
    expect(s.load()).toEqual({ enabled: false, redactEnv: [], diffs: false, shellLogs: true, resumable: false })
    expect(s.save({ enabled: false, redactEnv: [], shellLogs: 'yes' })).toMatchObject({ ok: false, code: 'invalid' })
    expect(s.load().shellLogs).toBe(true)
  })
})

describe('serve flags', () => {
  it('passes nothing when recording is off and no names are configured (the default)', () => {
    expect(serveFlags({ enabled: false, redactEnv: [] }, { HOME: '/h' })).toEqual({ args: [], recording: false, diffs: false, shellLogs: false, resumable: false, missing: [] })
  })
  it('passes --redact-env for set names and --record-values only when enabled', () => {
    expect(serveFlags({ enabled: true, redactEnv: ['A', 'B'] }, { A: 'secret', B: '' })).toEqual({ args: ['--redact-env', 'A', '--redact-env', 'B', '--record-values'], recording: true, diffs: false, shellLogs: false, resumable: false, missing: [] })
    expect(serveFlags({ enabled: false, redactEnv: ['A'] }, { A: 'secret' })).toEqual({ args: ['--redact-env', 'A'], recording: false, diffs: false, shellLogs: false, resumable: false, missing: [] })
  })
  it('keeps recording off and never passes an unset name, so serve still starts', () => {
    const flags = serveFlags({ enabled: true, redactEnv: ['A', 'GONE'] }, { A: 'secret' })
    expect(flags).toEqual({ args: ['--redact-env', 'A'], recording: false, diffs: false, shellLogs: false, resumable: false, missing: ['GONE'] })
  })
  it('reports unset names only when recording is enabled', () => {
    expect(serveFlags({ enabled: false, redactEnv: ['A', 'GONE'] }, { A: 'secret' })).toEqual({ args: ['--redact-env', 'A'], recording: false, diffs: false, shellLogs: false, resumable: false, missing: [] })
  })
  it('never puts an environment value into the arguments', () => {
    expect(JSON.stringify(serveFlags({ enabled: true, redactEnv: ['A'] }, { A: 'hunter2' }))).not.toContain('hunter2')
  })
  it('[F2.10-AC3] passes --record-diffs only for the diffs switch, independently of --record-values', () => {
    expect(serveFlags({ enabled: false, redactEnv: ['A'], diffs: true }, { A: 'secret' })).toEqual({ args: ['--redact-env', 'A', '--record-diffs'], recording: false, diffs: true, shellLogs: false, resumable: false, missing: [] })
    expect(serveFlags({ enabled: true, redactEnv: [], diffs: true }, {})).toEqual({ args: ['--record-values', '--record-diffs'], recording: true, diffs: true, shellLogs: false, resumable: false, missing: [] })
  })
  it('passes --keep-shell-logs only for the Shell logs switch', () => {
    expect(serveFlags({ enabled: false, redactEnv: [], diffs: false, shellLogs: true }, {})).toEqual({ args: ['--keep-shell-logs'], recording: false, diffs: false, shellLogs: true, resumable: false, missing: [] })
    expect(serveFlags({ enabled: false, redactEnv: ['A'], diffs: false, shellLogs: false }, { A: 'x' }).args).not.toContain('--keep-shell-logs')
    expect(serveFlags({ enabled: false, redactEnv: [] }, {}).args).not.toContain('--keep-shell-logs')
  })
  it('keeps Shell logs off while a listed --redact-env name is unset, and says which', () => {
    expect(serveFlags({ enabled: false, redactEnv: ['A', 'GONE'], diffs: false, shellLogs: true }, { A: 'secret' })).toEqual({ args: ['--redact-env', 'A'], recording: false, diffs: false, shellLogs: false, resumable: false, missing: ['GONE'] })
  })
  it('[F2.10-AC3] keeps diff recording off while a listed name is unset, and says which', () => {
    expect(serveFlags({ enabled: false, redactEnv: ['A', 'GONE'], diffs: true }, { A: 'secret' })).toEqual({ args: ['--redact-env', 'A'], recording: false, diffs: false, shellLogs: false, resumable: false, missing: ['GONE'] })
  })
})

describe('Settings: record run values', () => {
  const html = () =>
    renderToStaticMarkup(
      <>
        <ThemeProvider>
          <Settings initialGroup="recording" />
        </ThemeProvider>
      </>,
    )
  it('splits typed names on spaces and commas', () => {
    expect(parseNames(' A, B  C,,')).toEqual(['A', 'B', 'C'])
    expect(parseNames('')).toEqual([])
  })
})
