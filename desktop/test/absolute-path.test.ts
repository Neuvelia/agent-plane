import { describe, expect, it } from 'vitest'
import { isAbsolutePath } from '../electron/absolutePath.cjs'

// F2.14 requirement 2: a chosen agent program has an absolute path, by the engine's own rule.
describe('absolute agent program paths', () => {
  it('accepts an absolute POSIX path', () => {
    expect(isAbsolutePath('/opt/codex/bin/codex', 'linux')).toBe(true)
  })
  it('accepts a drive and a UNC path under the Windows rules', () => {
    for (const value of ['C:\\Tools\\codex.exe', '\\\\host\\share\\codex.exe']) expect(isAbsolutePath(value, 'win32'), value).toBe(true)
  })
  it('refuses a rooted Windows path without a drive: Go does not treat it as absolute', () => {
    for (const value of ['\\tools\\codex.exe', '/tools/codex.exe', 'C:codex.exe', '\\\\host']) expect(isAbsolutePath(value, 'win32'), value).toBe(false)
  })
  it('refuses an empty or relative path', () => {
    for (const value of ['', 'codex', './bin/codex', '../codex']) expect(isAbsolutePath(value, 'linux'), value).toBe(false)
  })
})
