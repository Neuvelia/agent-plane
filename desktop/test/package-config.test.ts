import { statSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { locateSidecar } from '../electron/sidecar.cjs'

interface PackageConfig {
  files: string[]
  extraResources: { from: string; to: string }[]
  publish: unknown
  mac: { target: { target: string; arch: string[] }[]; identity: string; notarize: boolean }
  asar: boolean
  electronFuses?: Record<string, boolean>
}

const config = createRequire(import.meta.url)('../electron-builder.cjs') as PackageConfig

describe('desktop package configuration', () => {
  it('[REL1-AC1] builds only a macOS arm64 .dmg, publishes nothing and has no signing identity', () => {
    expect(config.mac.target).toEqual([{ target: 'dmg', arch: ['arm64'] }])
    expect(config.publish).toBeNull()
    expect(config.mac.identity).toBe('-')
    expect(config.mac.notarize).toBe(false)
  })

  it('[REL1-AC1] copies the sidecar to the one path a packaged app resolves', () => {
    expect(config.extraResources[0]).toEqual({ from: 'release-sidecar/tarmind', to: 'bin/tarmind' })
    const resources = join('Tarmind.app', 'Contents', 'Resources')
    const r = locateSidecar({ packaged: true, resourcesPath: resources, platform: 'darwin', repoRoot: 'repo', env: {}, exists: () => true })
    expect(r.path).toBe(join(resources, ...config.extraResources[0]!.to.split('/')))
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] puts LICENSE, NOTICE and THIRD_PARTY_NOTICES into the resources, beside the engine only', () => {
    const [, ...licenses] = config.extraResources
    expect(licenses).toEqual(['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES'].map((name) => ({ from: `../${name}`, to: name })))
    for (const { from } of licenses) expect(statSync(resolve(__dirname, '..', from)).size, from).toBeGreaterThan(0)
  })

  it('[REL1-AC1] keeps sources, tests, Storybook, source maps and node_modules out of the app', () => {
    const included = config.files.filter((pattern) => !pattern.startsWith('!'))
    const allowed = ['package.json', 'electron/*.cjs', 'electron/*.json', 'dist/**', 'build/icons/']
    for (const pattern of included) expect(allowed.some((prefix) => pattern.startsWith(prefix)), pattern).toBe(true)
    expect(config.files).toContain('!**/*.map')
    expect(config.files).toContain('!node_modules/**')
  })

  // roadmap: REL1-AC7
  it('[REL1-AC7] starts the packaged binary only as this app, loaded from its checked app.asar', () => {
    expect(config.asar).toBe(true)
    expect(config.electronFuses).toEqual({
      runAsNode: false,
      enableNodeOptionsEnvironmentVariable: false,
      enableNodeCliInspectArguments: false,
      enableEmbeddedAsarIntegrityValidation: true,
      onlyLoadAppFromAsar: true,
    })
  })
})
