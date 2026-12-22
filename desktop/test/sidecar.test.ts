import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { binaryName, checkSidecarVersion, locateSidecar, resolveSidecar, versionMismatch } from '../electron/sidecar.cjs'

const repo = join('repo')

describe('sidecar binary resolution', () => {
  it('names the binary per platform', () => {
    expect(binaryName('win32')).toBe('agentplane.exe')
    expect(binaryName('linux')).toBe('agentplane')
    expect(binaryName('darwin')).toBe('agentplane')
  })

  it('looks for bin/agentplane.exe on Windows', () => {
    const r = resolveSidecar({ platform: 'win32', repoRoot: repo, env: {}, exists: () => true })
    expect(r.path).toBe(join(repo, 'bin', 'agentplane.exe'))
    expect(r.source).toBe('repo')
    expect(r.error).toBeUndefined()
  })

  it('looks for bin/agentplane on Linux and macOS', () => {
    for (const platform of ['linux', 'darwin']) {
      const r = resolveSidecar({ platform, repoRoot: repo, env: {}, exists: () => true })
      expect(r.path).toBe(join(repo, 'bin', 'agentplane'))
    }
  })

  it('lets AGENTPLANE_BIN override the default without probing the default', () => {
    const probed: string[] = []
    const r = resolveSidecar({
      platform: 'win32',
      repoRoot: repo,
      env: { AGENTPLANE_BIN: 'custom/engine.exe' },
      exists: (p: string) => (probed.push(p), true),
    })
    expect(r.path).toBe('custom/engine.exe')
    expect(r.source).toBe('AGENTPLANE_BIN')
    expect(probed).toEqual(['custom/engine.exe'])
  })

  it('ignores an empty AGENTPLANE_BIN', () => {
    const r = resolveSidecar({ platform: 'linux', repoRoot: repo, env: { AGENTPLANE_BIN: '' }, exists: () => true })
    expect(r.source).toBe('repo')
  })

  it('reports the tried path and how to build when the binary is missing', () => {
    const r = resolveSidecar({ platform: 'win32', repoRoot: repo, env: {}, exists: () => false })
    expect(r.path).toBe(join(repo, 'bin', 'agentplane.exe'))
    expect(r.error).toContain(join(repo, 'bin', 'agentplane.exe'))
    expect(r.error).toContain('make build')
    expect(r.error).toContain('AGENTPLANE_BIN')
  })

  it('names the override path when the override is missing', () => {
    const r = resolveSidecar({ platform: 'linux', repoRoot: repo, env: { AGENTPLANE_BIN: '/nope/ap' }, exists: () => false })
    expect(r.error).toContain('/nope/ap')
    expect(r.error).toContain('AGENTPLANE_BIN')
  })
})

const resources = join('App.app', 'Contents', 'Resources')
const bundled = join(resources, 'bin', 'agentplane')

describe('packaged sidecar resolution', () => {
  // roadmap: REL1-AC5 (the packaged app runs its bundled sidecar; the Dock start is docs/validation/REL1-macos-dmg.md)
  it('[REL1-AC2] runs only the engine in the app resources, even with AGENTPLANE_BIN set', () => {
    const probed: string[] = []
    const r = locateSidecar({
      packaged: true,
      resourcesPath: resources,
      platform: 'darwin',
      repoRoot: repo,
      env: { AGENTPLANE_BIN: '/tmp/other-engine' },
      exists: (p: string) => (probed.push(p), true),
    })
    expect(r).toEqual({ path: bundled, source: 'resources' })
    expect(probed).toEqual([bundled])
  })

  it('[REL1-AC2] reports a missing bundled engine without falling back to the override or the repository', () => {
    const probed: string[] = []
    const r = locateSidecar({
      packaged: true,
      resourcesPath: resources,
      platform: 'darwin',
      repoRoot: repo,
      env: { AGENTPLANE_BIN: '/tmp/other-engine' },
      exists: (p: string) => (probed.push(p), false),
    })
    expect(r.path).toBe(bundled)
    expect(r.error).toContain(bundled)
    expect(r.error).toContain('make desktop-package')
    expect(r.error).not.toContain('AGENTPLANE_BIN')
    expect(probed).toEqual([bundled])
  })

  it('[REL1-AC2] keeps AGENTPLANE_BIN and the repository default for an unpackaged app', () => {
    const base = { resourcesPath: resources, platform: 'darwin', repoRoot: repo, exists: () => true }
    expect(locateSidecar({ ...base, packaged: false, env: { AGENTPLANE_BIN: '/tmp/other-engine' } }).path).toBe('/tmp/other-engine')
    expect(locateSidecar({ ...base, packaged: false, env: {} }).path).toBe(join(repo, 'bin', 'agentplane'))
  })
})

type Callback = (err: Error | null, stdout: string, stderr: string) => void
const fakeVersion = (result: { stdout?: string; error?: Error }) => {
  const calls: { file: string; args: string[]; options: Record<string, unknown> }[] = []
  const execFile = (file: string, args: string[], options: object, callback: Callback) => {
    calls.push({ file, args, options: options as Record<string, unknown> })
    callback(result.error ?? null, result.stdout ?? '', '')
  }
  return { calls, execFile }
}

describe('packaged sidecar version check', () => {
  it('[REL1-AC3] accepts an engine that reports the app version', async () => {
    const fake = fakeVersion({ stdout: '0.0.0\n' })
    expect(await checkSidecarVersion(bundled, '0.0.0', { execFile: fake.execFile })).toBeNull()
    expect(fake.calls).toHaveLength(1)
    const [call] = fake.calls
    expect(call?.file).toBe(bundled)
    expect(call?.args).toEqual(['version'])
    expect(call?.options.env).toEqual({})
    expect(call?.options.timeout).toBeGreaterThan(0)
  })

  it('[REL1-AC3] refuses an engine of another version, naming both versions and the fix', async () => {
    const fake = fakeVersion({ stdout: '0.0.0-dev\n' })
    const error = await checkSidecarVersion(bundled, '0.0.0', { execFile: fake.execFile })
    expect(error).toContain('0.0.0-dev')
    expect(error).toContain('version 0.0.0.')
    expect(error).toContain(bundled)
    expect(error).toContain('make desktop-package')
  })

  it('[REL1-AC3] refuses an engine whose version cannot be read', async () => {
    const failed = fakeVersion({ error: new Error('spawn EACCES') })
    expect(await checkSidecarVersion(bundled, '0.0.0', { execFile: failed.execFile })).toContain('cannot read the version')
    const empty = fakeVersion({ stdout: '' })
    expect(await checkSidecarVersion(bundled, '0.0.0', { execFile: empty.execFile })).toContain('empty output')
    const thrown = (): never => {
      throw new Error('bad path')
    }
    expect(await checkSidecarVersion(bundled, '0.0.0', { execFile: thrown })).toContain('bad path')
  })

  it('[REL1-AC3] compares the exact first line, not a prefix', () => {
    expect(versionMismatch({ binary: bundled, expected: '0.1.0', reported: '0.1.0' })).toBeNull()
    expect(versionMismatch({ binary: bundled, expected: '0.1.0', reported: '0.1.0-rc.1' })).toContain('0.1.0-rc.1')
    expect(versionMismatch({ binary: bundled, expected: '0.1.0', reported: '0.1' })).not.toBeNull()
  })
})
