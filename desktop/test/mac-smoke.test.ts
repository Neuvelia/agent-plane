import { spawnSync } from 'node:child_process'
import { existsSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createRequire } from 'node:module'
import { Readable } from 'node:stream'
import { describe, expect, it } from 'vitest'

const { freshEnvironment, bundledPid, loopbackListener, messages } = createRequire(import.meta.url)('../e2e/mac-smoke.cjs') as {
  freshEnvironment(work: string): { TARMIND_BIN: string }
  bundledPid(output: string, parent: number): number
  loopbackListener(output: string, pid: number): string
  messages(input: Readable): AsyncGenerator<unknown>
}

describe('packaged macOS smoke', () => {
  it.skipIf(process.platform === 'win32')('[REL1-AC19] detects an override probe even with an empty environment', () => {
    const work = mkdtempSync(join(tmpdir(), 'mac smoke-'))
    try {
      const { TARMIND_BIN } = freshEnvironment(work)
      const probe = spawnSync(TARMIND_BIN, ['version'], { env: {}, cwd: work })
      expect(probe.status).toBe(1)
      expect(existsSync(TARMIND_BIN + '.ran')).toBe(true)
    } finally {
      rmSync(work, { recursive: true, force: true })
    }
  })

  it('[REL1-AC19] requires one process using the bundled executable, owned by this app', () => {
    expect(bundledPid('p42\nR12\nftxt\n', 12)).toBe(42)
    expect(() => bundledPid('p42\nR120\nftxt\n', 12)).toThrow()
    expect(() => bundledPid('p42\nR12\nftxt\np43\nR12\nftxt\n', 12)).toThrow()
    expect(() => bundledPid('', 12)).toThrow()
  })

  it('[REL1-AC19] accepts only a single loopback TCP listener belonging to that sidecar', () => {
    const valid = 'p42\nf6\nn127.0.0.1:41234\n'
    expect(loopbackListener(valid, 42)).toBe('127.0.0.1:41234')
    for (const host of ['*', '[::]', '0.0.0.0', '192.168.1.2', '127.0.0.10']) {
      expect(() => loopbackListener(valid.replace('127.0.0.1', host), 42)).toThrow()
    }
    expect(() => loopbackListener(valid + 'f7\nn*:40123\n', 42)).toThrow()
    expect(() => loopbackListener(valid, 43)).toThrow()
    expect(() => loopbackListener('p42\n', 42)).toThrow()
  })

  it('[REL1-AC19] reads split and adjacent debugging pipe messages and fails on premature EOF', async () => {
    const frames = messages(Readable.from(['{"id":', '1}\0{"id":2}\0']))
    expect((await frames.next()).value).toEqual({ id: 1 })
    expect((await frames.next()).value).toEqual({ id: 2 })
    await expect(frames.next()).rejects.toThrow('closed its debugging pipe')
  })
})
