import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { locateSidecar } from '../electron/sidecar.cjs'

interface LinuxFormat {
  artifactName: string
}

interface PackageConfig {
  linux: {
    target: { target: string; arch: string[] }[]
    executableName: string
    executableArgs?: string[]
    syncDesktopName: boolean
    desktop?: unknown
    icon: string
    maintainer: string
    description: string
  }
  toolsets: { appimage: string }
  appImage: LinuxFormat & { executableArgs?: string[] }
  deb: LinuxFormat & { packageName: string; depends: string[]; afterInstall?: string; afterRemove?: string; appArmorProfile?: string; fpm?: string[] }
  afterPack: string
  files: string[]
  extraResources: { from: string; to: string }[]
  publish: unknown
  mac: { target: { target: string; arch: string[] }[]; identity: string; notarize: boolean }
  dmg: { artifactName: string }
  asar: boolean
  electronFuses?: Record<string, boolean>
}

const config = createRequire(import.meta.url)('../electron-builder.cjs') as PackageConfig
const packageJson = createRequire(import.meta.url)('../package.json') as Record<string, string>

// Run the actual recipe against stand-ins in an empty checkout. In particular,
// a missing architecture argument must not silently package the host Electron.
function macBuild(host: string, arch?: string) {
  const cwd = mkdtempSync(join(tmpdir(), 'tarmind-mac-'))
  const stub = (name: string, script: string) => writeFileSync(join(cwd, name), `#!/bin/sh\n${script}\n`, { mode: 0o755 })
  try {
    mkdirSync(join(cwd, 'desktop'))
    stub('uname', 'echo Darwin')
    stub('go', `case "$1" in
      env) echo "$HOST_ARCH" ;;
      run) echo "$3" ;;
      build) echo "sidecar $GOOS/$GOARCH $*" ;;
    esac`)
    stub('npm', 'echo "npm $*"')
    stub('npx', 'echo "npx $*"')
    const args = ['-sf', resolve(__dirname, '../../Makefile'), 'desktop-package', 'TAG=v0.1.0-alpha.1']
    if (arch !== undefined) args.push(`ARCH=${arch}`)
    return spawnSync('make', args, { cwd, env: { PATH: `${cwd}:${process.env.PATH}`, HOST_ARCH: host }, encoding: 'utf8' })
  } finally {
    rmSync(cwd, { recursive: true, force: true })
  }
}

describe.skipIf(process.platform === 'win32')('macOS packaging recipe', () => {
  // roadmap: REL1-AC17
  it.each([
    ['arm64', undefined, 'arm64', 'arm64'],
    ['amd64', undefined, 'amd64', 'x64'],
    ['arm64', 'amd64', 'amd64', 'x64'],
    ['amd64', 'arm64', 'arm64', 'arm64'],
  ])('[REL1-AC17] pairs the tagged app and sidecar on %s with ARCH=%s', (host, arch, go, electron) => {
    const result = macBuild(host!, arch)
    expect(result.status, result.stderr).toBe(0)
    expect(result.stdout).toContain(`sidecar darwin/${go} build -trimpath -ldflags 0.1.0-alpha.1 -o desktop/release-sidecar/tarmind`)
    expect(result.stdout).toContain(`electron-builder --mac dmg --${electron} --publish never -c.extraMetadata.version=0.1.0-alpha.1`)
  })

  it('[REL1-AC17] refuses an unsupported architecture before building', () => {
    const result = macBuild('arm64', 'universal')
    expect(result.status).toBe(2)
    expect(result.stderr).toContain('ARCH is amd64 or arm64')
    expect(result.stdout).toBe('')
  })
})

describe('desktop package configuration', () => {
  it('[REL1-AC17] names the Intel and Apple silicon disk images by Electron architecture', () => {
    expect(config.mac.target).toEqual([{ target: 'dmg', arch: ['x64', 'arm64'] }])
    expect(config.dmg.artifactName).toBe('${productName}-${version}-${arch}.${ext}')
  })

  it('[REL1-AC1] publishes nothing and uses only an ad-hoc signature', () => {
    expect(config.publish).toBeNull()
    expect(config.mac.identity).toBe('-')
    expect(config.mac.notarize).toBe(false)
  })

  // roadmap: REL1-AC17
  it('[REL1-AC17] builds an AppImage and a .deb for amd64 and arm64, under names like the CLI archives', () => {
    expect(config.linux.target).toEqual([
      { target: 'AppImage', arch: ['x64', 'arm64'] },
      { target: 'deb', arch: ['x64', 'arm64'] },
    ])
    for (const format of [config.appImage, config.deb]) expect(format.artifactName).toBe('tarmind-desktop-${version}-linux-${env.TARMIND_ARCH}.${ext}')
    expect(config.deb.packageName).toBe('tarmind-desktop')
    // Not `tarmind`: a .deb links the executable into /usr/bin, where the CLI is.
    expect(config.linux.executableName).toBe('tarmind-desktop')
    expect(config.linux.syncDesktopName).toBe(true)
    expect(packageJson.desktopName).toBe('tarmind-desktop.desktop')
    expect(statSync(resolve(__dirname, '..', config.linux.icon, '512x512.png')).size).toBeGreaterThan(0)
  })

  it('[REL1-AC17] carries a maintainer, a homepage and the license the repository has, and calls nothing open source', () => {
    expect(config.linux.maintainer).toContain('hello@neuvelia.com')
    expect(readFileSync(resolve(__dirname, '../../NOTICE'), 'utf8')).toContain('hello@neuvelia.com')
    expect(packageJson.homepage).toBe('https://github.com/Neuvelia/tarmind')
    expect(packageJson.license).toBe('PolyForm-Noncommercial-1.0.0')
    expect(`${config.linux.description}`).toContain('Source-available')
    expect(JSON.stringify(config).toLowerCase()).not.toContain('open source')
  })

  // roadmap: REL1-AC17
  it('[REL1-AC17] adds no switch to the launch of the app and keeps the AppImage runtime that adds none', () => {
    expect(config.linux.executableArgs).toBeUndefined()
    expect(config.linux.desktop).toBeUndefined()
    expect(config.appImage.executableArgs).toBeUndefined()
    // With the default toolset 0.0.0 electron-builder writes --no-sandbox into the .desktop file.
    expect(config.toolsets.appimage).toBe('1.0.3')
    const appRun = readFileSync(resolve(__dirname, '../linux/AppRun'), 'utf8')
    expect(appRun.split('\n').filter((l) => l && !l.startsWith('#'))).toEqual(['exec "$(dirname "$(readlink -f "$0")")/tarmind-desktop" "$@"'])
    expect(statSync(resolve(__dirname, '../linux/AppRun')).mode & 0o111).not.toBe(0)
  })

  // roadmap: REL1-AC17
  it('[REL1-AC17] installs with the maintainer scripts and AppArmor profile that were read, and no others', () => {
    for (const custom of [config.deb.afterInstall, config.deb.afterRemove, config.deb.appArmorProfile]) expect(custom).toBeUndefined()
    // fpm's options can add scripts, so the only one is the copyright file.
    expect(config.deb.fpm).toEqual([`${resolve(__dirname, '../../NOTICE')}=/usr/share/doc/tarmind-desktop/copyright`])
    // What runs as root at installation. An electron-builder upgrade that changes
    // one of these fails here until someone has read the new file.
    const reviewed = {
      'after-install.tpl': '228d700c9698f3d879d03d395f40aa979ed0729d8b5a376b6fcf35a4a72c6006',
      'after-remove.tpl': 'c454c4d77e217575bb5eb6c1dc13147c0be9ec193c41242bee8c8747e5d62801',
      'apparmor-profile.tpl': '602d133ff00bea2636778e10eb7981b51e96038d1fe398ac9a51790071f79699',
    }
    for (const [name, hash] of Object.entries(reviewed)) {
      const text = readFileSync(resolve(__dirname, '../node_modules/app-builder-lib/templates/linux', name))
      expect(createHash('sha256').update(text).digest('hex'), name).toBe(hash)
    }
  })

  // roadmap: REL1-AC17
  it('[REL1-AC17] sets the umask before make builds anything a Linux package holds', () => {
    const makefile = readFileSync(resolve(__dirname, '../../Makefile'), 'utf8')
    const recipe = makefile.slice(makefile.indexOf('\ndesktop-package-linux:'), makefile.indexOf('\nrelease-archives:'))
    const umask = recipe.indexOf('umask 022')
    expect(umask).toBeGreaterThan(0)
    for (const step of ['go run ./scripts/versionstamp', 'go build', 'npm ci', 'electron-builder']) expect(umask, step).toBeLessThan(recipe.indexOf(step))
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
