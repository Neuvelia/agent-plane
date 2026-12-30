import { createHash } from 'node:crypto'
import { copyFileSync, mkdirSync, mkdtempSync, realpathSync, renameSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

const load = createRequire(import.meta.url)
const asar = load('@electron/asar') as { createPackage(source: string, destination: string): Promise<void> }
const { checkMacApp } = load('../e2e/mac-contents.cjs') as {
  checkMacApp(app: string, dmg: string, tools: {
    chromiumDigest: string
    run(command: string, args: string[]): string
    checkSidecarVersion(binary: string, version: string): Promise<string | null>
  }): Promise<void>
}

const repo = resolve(__dirname, '../..')
const version = '0.1.0-alpha.1'
let work: string
let app: string
let resources: string
const write = (file: string, text: string) => {
  mkdirSync(dirname(file), { recursive: true })
  writeFileSync(file, text, { mode: 0o755 })
}

beforeEach(() => {
  work = realpathSync(mkdtempSync(join(tmpdir(), 'tarmind-mac-test-')))
  app = join(work, 'Tarmind.app')
  resources = join(app, 'Contents', 'Resources')
  write(join(app, 'Contents', 'Info.plist'), 'metadata')
  write(join(app, 'Contents', 'MacOS', 'Tarmind'), 'app')
  write(join(resources, 'bin', 'tarmind'), 'sidecar')
  for (const name of ['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES']) copyFileSync(join(repo, name), join(resources, name))
  copyFileSync(join(repo, 'desktop/node_modules/electron/LICENSE'), join(resources, 'LICENSE.electron.txt'))
  write(join(resources, 'LICENSES.chromium.html'), 'Chromium Copyright')
})
afterEach(() => rmSync(work, { recursive: true, force: true }))

// Use real files and an ASAR on every host. Only macOS tools and the Go process are stand-ins.
interface Fixture {
  arch?: string
  engine?: string
  bundle?: string
  metadata?: string
  reported?: string
  mutate?: () => void
}

async function inspect({ arch = 'arm64', engine = arch, bundle = version, metadata = version, reported = version, mutate }: Fixture = {}) {
  const source = join(work, 'source')
  write(join(source, 'package.json'), JSON.stringify({ version: metadata }))
  await asar.createPackage(source, join(resources, 'app.asar'))
  mutate?.()
  const sidecar = join(resources, 'bin', 'tarmind')
  return checkMacApp(app, `Tarmind-${version}-${arch}.dmg`, {
    chromiumDigest: createHash('sha256').update('Chromium Copyright').digest('hex'),
    run(command, args) {
      if (mutate) throw new Error(`unexpected tool before rejecting unsafe paths: ${command}`)
      if (command === 'codesign') return ''
      if (command === 'plutil') return bundle
      expect(command).toBe('lipo')
      const target = args[1] === sidecar ? engine : arch
      return target === 'x64' ? 'x86_64' : target
    },
    async checkSidecarVersion(binary, expected) {
      expect(binary).toBe(sidecar)
      return reported === expected ? null : 'wrong sidecar version'
    },
  })
}

describe('the app installed from a DMG', () => {
  it.each(['arm64', 'x64'])('[REL1-AC17] accepts a matching %s app and engine', async (arch) => {
    await expect(inspect({ arch })).resolves.toBeUndefined()
  })

  it('[REL1-AC17] rejects an Intel engine in an Apple silicon app', async () => {
    await expect(inspect({ engine: 'x64' })).rejects.toThrow(/x86_64/)
  })

  it('[REL1-AC1] rejects source maps in the packaged renderer', async () => {
    write(join(work, 'source', 'dist', 'renderer.js.map'), '{}')
    await expect(inspect()).rejects.toThrow('unexpected files in app.asar')
  })

  it.each([
    [{ bundle: '0.0.0' }, 'Info.plist'],
    [{ metadata: '0.0.0' }, 'app.asar'],
    [{ reported: '0.0.0' }, 'wrong sidecar version'],
  ] as const)('[REL1-AC17] rejects a stale version in %j', async (override, message) => {
    await expect(inspect(override)).rejects.toThrow(message)
  })

  it.each(['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES', 'LICENSE.electron.txt', 'LICENSES.chromium.html'])(
    '[REL1-AC18] rejects a missing %s', async (name) => {
      rmSync(join(resources, name))
      await expect(inspect()).rejects.toThrow(name)
    },
  )

  it.each([
    '.', 'Contents', 'Contents/MacOS', 'Contents/MacOS/Tarmind', 'Contents/Info.plist',
    'Contents/Resources', 'Contents/Resources/bin', 'Contents/Resources/bin/tarmind',
    ...['app.asar', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES', 'LICENSE.electron.txt', 'LICENSES.chromium.html']
      .map((name) => `Contents/Resources/${name}`),
  ])('[REL1-AC18] rejects a symlink at %s before running any tool', async (relative) => {
    const original = join(app, relative)
    const target = join(work, 'redirected')
    const mutate = () => {
      renameSync(original, target)
      symlinkSync(target, original)
    }
    await expect(inspect({ mutate })).rejects.toThrow(`inside the app: ${original}`)
  })

  it('[REL1-AC18] rejects a directory in place of app.asar', async () => {
    const archive = join(resources, 'app.asar')
    const mutate = () => {
      rmSync(archive)
      mkdirSync(archive)
    }
    await expect(inspect({ mutate })).rejects.toThrow(`regular file inside the app: ${archive}`)
  })

  it('[REL1-AC18] rejects truncated Chromium notices', async () => {
    write(join(resources, 'LICENSES.chromium.html'), 'Chromium')
    await expect(inspect()).rejects.toThrow('unexpected LICENSES.chromium.html')
  })

  it('[REL1-AC18] rejects a notices file with the Geist texts removed', async () => {
    write(join(resources, 'THIRD_PARTY_NOTICES'), 'Bundled font: LICENSE-Geist.txt\nBundled font: LICENSE-Geist-Mono.txt')
    await expect(inspect()).rejects.toThrow('THIRD_PARTY_NOTICES differs')
  })
})
