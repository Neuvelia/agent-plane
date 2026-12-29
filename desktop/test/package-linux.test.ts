import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, readlinkSync, rmSync, statSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { findViolations, maintainerScript, squashfsOffset } from '../e2e/package-rules.cjs'
import afterPack from '../linux/afterPack.cjs'
import { prepare } from '../linux/appimageTools.cjs'
import { elfArch } from '../linux/elf.cjs'

const repo = resolve(__dirname, '../..')
const asar = createRequire(import.meta.url)('@electron/asar') as { createPackage(source: string, destination: string): Promise<void> }
const X64 = 1
const ARM64 = 3

let work = ''
beforeEach(() => {
  work = mkdtempSync(join(tmpdir(), 'tarmind-package-test-'))
})
afterEach(() => rmSync(work, { recursive: true, force: true }))

const write = (file: string, content: string | Buffer, mode = 0o644) => {
  mkdirSync(dirname(file), { recursive: true })
  writeFileSync(file, content)
  chmodSync(file, mode)
}

// The 20 bytes elfArch reads: magic, class, byte order and e_machine.
const elf = (machine: number) => {
  const header = Buffer.alloc(20)
  header.write('\x7fELF\x02\x01', 'latin1')
  header.writeUInt16LE(machine, 18)
  return header
}
const amd64 = elf(62)
const arm64 = elf(183)

describe('afterPack of a Linux package', () => {
  const pack = (arch: number, targets: string[], platform = 'linux') => afterPack({ electronPlatformName: platform, appOutDir: work, arch, targets: targets.map((name) => ({ name })) })
  const sidecar = () => join(work, 'resources', 'bin', 'tarmind')

  // roadmap: REL1-AC17
  it('[REL1-AC17] accepts only the sidecar of the architecture it packages', async () => {
    write(sidecar(), arm64)
    await expect(pack(ARM64, ['deb'])).resolves.toBeUndefined()
    await expect(pack(X64, ['deb'])).rejects.toThrow('the sidecar in release-sidecar is arm64, but the package is x64')
    write(sidecar(), 'not a binary at all, but long enough to read')
    await expect(pack(X64, ['deb'])).rejects.toThrow('not an ELF file')
  })

  it('[REL1-AC17] replaces the launcher of an AppImage, and only of an AppImage', async () => {
    write(sidecar(), amd64)
    await pack(X64, ['deb'])
    expect(existsSync(join(work, 'AppRun'))).toBe(false)
    await pack(X64, ['appImage'])
    expect(readFileSync(join(work, 'AppRun'))).toEqual(readFileSync(join(repo, 'desktop/linux/AppRun')))
    expect(statSync(join(work, 'AppRun')).mode & 0o777).toBe(0o755)
  })

  it('[REL1-AC1] leaves a macOS package alone', async () => {
    await expect(pack(ARM64, ['dmg'], 'darwin')).resolves.toBeUndefined()
    expect(readdirSync(work)).toEqual([])
  })

  it('reads the architecture from an ELF header', () => {
    write(join(work, 'other'), elf(40))
    write(join(work, 'short'), 'x')
    expect(elfArch(join(work, 'other'))).toBe('ELF machine 40')
    expect(elfArch(join(work, 'short'))).toBe('not an ELF file')
  })
})

describe('AppImage toolset', () => {
  // roadmap: REL1-AC18
  it('[REL1-AC18] drops the libraries electron-builder would put into every AppImage, keeping the links', async () => {
    const tools = join(work, 'tools')
    write(join(tools, 'appimage-tool'), 'tool', 0o755)
    symlinkSync('appimage-tool', join(tools, 'mksquashfs'))
    write(join(tools, 'lib', 'x64', 'libindicator3.so.7'), 'library')
    write(join(tools, 'lib', 'arm64', 'libindicator3.so.7'), 'library')
    const out = join(work, 'out')
    await prepare(out, async () => ({ mksquashfs: join(tools, 'mksquashfs') }))
    for (const arch of ['x64', 'arm64']) expect(readdirSync(join(out, 'lib', arch)), arch).toEqual([])
    expect(readlinkSync(join(out, 'mksquashfs'))).toBe('appimage-tool')
    expect(readdirSync(join(tools, 'lib', 'x64'))).toEqual(['libindicator3.so.7'])
  })
})

describe('rules for a built package', () => {
  const version = '1.2.3-alpha.1'

  // A .deb that breaks no rule, so that each test breaks exactly one.
  async function goodDeb() {
    const root = join(work, 'root')
    const control = join(work, 'control')
    const app = join(root, 'opt', 'Tarmind')
    for (const name of ['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES']) write(join(app, 'resources', name), readFileSync(join(repo, name)))
    for (const name of ['LICENSE.electron.txt', 'LICENSES.chromium.html']) write(join(app, name), 'electron licenses')
    write(join(app, 'tarmind-desktop'), amd64, 0o755)
    write(join(app, 'resources', 'bin', 'tarmind'), amd64, 0o755)
    write(join(work, 'asar', 'package.json'), JSON.stringify({ version }))
    await asar.createPackage(join(work, 'asar'), join(app, 'resources', 'app.asar'))
    write(join(root, 'usr/share/applications/tarmind-desktop.desktop'), '[Desktop Entry]\nExec=/opt/Tarmind/tarmind-desktop %U\n')
    write(join(control, 'control'), 'Package: tarmind-desktop\nVersion: 1.2.3~alpha.1\n')
    write(join(control, 'postinst'), maintainerScript('after-install.tpl'), 0o755)
    write(join(control, 'postrm'), maintainerScript('after-remove.tpl'), 0o755)
    return { kind: 'deb' as const, root, control, app, version, arch: 'amd64' }
  }

  // roadmap: REL1-AC18
  it('[REL1-AC18] passes a package that holds every license file, both binaries and only reviewed scripts', async () => {
    expect(findViolations(await goodDeb())).toEqual([])
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] names each license file that is missing or changed', async () => {
    const deb = await goodDeb()
    for (const name of ['resources/LICENSE', 'resources/NOTICE', 'LICENSE.electron.txt', 'LICENSES.chromium.html']) rmSync(join(deb.app, name))
    write(join(deb.app, 'resources', 'THIRD_PARTY_NOTICES'), 'something else')
    const found = findViolations(deb).join('\n')
    for (const name of ['resources/LICENSE ', 'resources/NOTICE', 'resources/THIRD_PARTY_NOTICES', 'LICENSE.electron.txt', 'LICENSES.chromium.html', 'Geist']) expect(found).toContain(name)
  })

  // roadmap: REL1-AC17
  it.each([
    ['a sandbox switch in the .desktop file', 'root/usr/share/applications/tarmind-desktop.desktop', 'Exec=/opt/Tarmind/tarmind-desktop --no-sandbox %U\n', 'switches the sandbox off'],
    ['a sandbox switch in a maintainer script', 'control/postinst', '#!/bin/sh\necho --disable-setuid-sandbox\n', 'switches the sandbox off'],
    ['another maintainer script', 'control/postinst', '#!/bin/sh\n', 'postinst is not the reviewed script'],
    ['one more script that runs as root', 'control/preinst', '#!/bin/sh\n', 'control scripts are'],
    ['a sidecar of another architecture', 'root/opt/Tarmind/resources/bin/tarmind', arm64, 'bin/tarmind is arm64'],
    ['another version in the control file', 'control/control', 'Package: tarmind-desktop\nVersion: 0.0.0\n', 'no "Version: 1.2.3~alpha.1"'],
  ])('[REL1-AC17] refuses %s', async (_name, file, contentOf, message) => {
    const deb = await goodDeb()
    write(join(work, file), contentOf)
    expect(findViolations(deb).join('\n')).toContain(message)
  })

  it('[REL1-AC17] refuses a setuid file and an app of another version than the file name', async () => {
    const deb = await goodDeb()
    chmodSync(join(deb.app, 'tarmind-desktop'), 0o4755)
    expect(findViolations({ ...deb, version: '9.0.0' }).join('\n')).toMatch(/mode 4755[\s\S]*app\.asar is version 1\.2\.3-alpha\.1/)
  })

  it('[REL1-AC17] refuses an AppImage with another launcher or with bundled libraries', async () => {
    const deb = await goodDeb()
    const app = deb.app
    write(join(app, 'AppRun'), '#!/bin/sh\nexec ./tarmind-desktop --no-sandbox\n', 0o755)
    write(join(app, 'tarmind-desktop.desktop'), 'Exec=AppRun %U\n')
    write(join(app, 'usr', 'lib', 'libnotify.so.4'), 'library')
    const found = findViolations({ ...deb, kind: 'AppImage', root: app }).join('\n')
    expect(found).toContain('AppRun is not desktop/linux/AppRun')
    expect(found).toContain('AppRun switches the sandbox off')
    expect(found).toContain('usr/lib holds libraries')
  })

  it('finds where the file system of an AppImage starts: after the section headers of its runtime', () => {
    const header = Buffer.alloc(64)
    header.writeBigUInt64LE(1000n, 40)
    header.writeUInt16LE(64, 58)
    header.writeUInt16LE(3, 60)
    write(join(work, 'image'), header)
    expect(squashfsOffset(join(work, 'image'))).toBe(1192)
  })
})
