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

const modeOf = (file: string) => statSync(file).mode & 0o7777

describe('afterPack of a Linux package', () => {
  const app = () => join(work, 'app')
  const sidecar = () => join(app(), 'resources', 'bin', 'tarmind')
  // A checkout as a umask of 002 leaves it.
  const project = () => join(work, 'repo', 'desktop')
  beforeEach(() => {
    write(join(project(), 'build', 'icons', '16x16.png'), 'icon', 0o664)
    write(join(work, 'repo', 'NOTICE'), 'notice', 0o664)
  })
  const pack = (arch: number, targets: string[], platform = 'linux') =>
    afterPack({ electronPlatformName: platform, appOutDir: app(), arch, targets: targets.map((name) => ({ name })), packager: { projectDir: project() } })

  // roadmap: REL1-AC17
  it('[REL1-AC17] accepts only the sidecar of the architecture it packages', async () => {
    write(sidecar(), arm64, 0o755)
    await expect(pack(ARM64, ['deb'])).resolves.toBeUndefined()
    await expect(pack(X64, ['deb'])).rejects.toThrow('the sidecar in release-sidecar is arm64, but the package is x64')
    write(sidecar(), 'not a binary at all, but long enough to read')
    await expect(pack(X64, ['deb'])).rejects.toThrow('not an ELF file')
  })

  it('[REL1-AC17] replaces the launcher of an AppImage, and only of an AppImage', async () => {
    write(sidecar(), amd64)
    await pack(X64, ['deb'])
    expect(existsSync(join(app(), 'AppRun'))).toBe(false)
    await pack(X64, ['appImage'])
    expect(readFileSync(join(app(), 'AppRun'))).toEqual(readFileSync(join(repo, 'desktop/linux/AppRun')))
    expect(modeOf(join(app(), 'AppRun'))).toBe(0o755)
  })

  // roadmap: REL1-AC17
  it('[REL1-AC17] gives every packaged file the same mode whatever the umask of the checkout was', async () => {
    write(sidecar(), amd64, 0o775)
    write(join(app(), 'resources', 'LICENSE'), 'license', 0o664)
    write(join(app(), 'locales', 'pl.pak'), 'locale', 0o600)
    chmodSync(join(app(), 'locales'), 0o775)
    await pack(X64, ['deb'])
    const modes = ['.', 'locales', 'resources', 'resources/bin/tarmind', 'resources/LICENSE', 'locales/pl.pak'].map((name) => modeOf(join(app(), name)))
    expect(modes).toEqual([0o755, 0o755, 0o755, 0o755, 0o644, 0o644])
    for (const source of [join(project(), 'build', 'icons', '16x16.png'), join(work, 'repo', 'NOTICE')]) expect(modeOf(source), source).toBe(0o644)
  })

  it('[REL1-AC1] leaves a macOS package alone', async () => {
    await expect(pack(ARM64, ['dmg'], 'darwin')).resolves.toBeUndefined()
    expect(existsSync(app())).toBe(false)
    expect(modeOf(join(work, 'repo', 'NOTICE'))).toBe(0o664)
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

  // What `dpkg-deb -c` prints for one entry.
  const listed = (mode: string, owner: string, name: string) => `${mode} ${owner}         12 2026-01-02 03:04 ${name}\n`
  const listing = listed('drwxr-xr-x', 'root/root', './opt/') + listed('-rwxr-xr-x', '0/0', './opt/Tarmind/tarmind-desktop')

  // The directories of a fixture, whatever the umask of the test run is.
  const plainDirs = (dir: string) => {
    chmodSync(dir, 0o755)
    for (const entry of readdirSync(dir, { withFileTypes: true })) if (entry.isDirectory()) plainDirs(join(dir, entry.name))
  }

  // A .deb that breaks no rule, so that each test breaks exactly one.
  const metadata = 'Package: tarmind-desktop\nVersion: 1.2.3~alpha.1\nArchitecture: amd64\n'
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
    chmodSync(join(app, 'resources', 'app.asar'), 0o644)
    write(join(root, 'usr/share/applications/tarmind-desktop.desktop'), '[Desktop Entry]\nExec=/opt/Tarmind/tarmind-desktop %U\n')
    write(join(control, 'control'), metadata)
    write(join(control, 'postinst'), maintainerScript('after-install.tpl'), 0o755)
    write(join(control, 'postrm'), maintainerScript('after-remove.tpl'), 0o755)
    write(join(app, 'resources', 'apparmor-profile'), maintainerScript('apparmor-profile.tpl'))
    plainDirs(root)
    return { kind: 'deb' as const, root, control, app, listing, version, arch: 'amd64' }
  }

  it('[REL1-AC17] accepts arm64 when the binaries, control and filename agree', async () => {
    const deb = await goodDeb()
    for (const binary of ['tarmind-desktop', 'resources/bin/tarmind']) write(join(deb.app, binary), arm64, 0o755)
    write(join(deb.control, 'control'), metadata.replace('amd64', 'arm64'))
    expect(findViolations({ ...deb, arch: 'arm64' })).toEqual([])
  })

  it.each([
    ['another package', metadata.replace('tarmind-desktop', 'other'), 'Package: tarmind-desktop'],
    ['another version', metadata.replace('1.2.3~alpha.1', '0.0.0'), 'Version: 1.2.3~alpha.1'],
    ['another architecture', metadata.replace('amd64', 'arm64'), 'Architecture: amd64'],
    ['a missing architecture', metadata.replace('Architecture: amd64', ''), 'Architecture: amd64'],
    ['a conflicting field', metadata + 'architecture: arm64\n', 'Architecture: amd64'],
  ])('[REL1-AC17] rejects %s in the Debian control file', async (_name, fields, expected) => {
    const deb = await goodDeb()
    write(join(deb.control, 'control'), fields)
    expect(findViolations(deb)).toEqual([`control must contain exactly one "${expected}"`])
  })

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
  ])('[REL1-AC17] refuses %s', async (_name, file, contentOf, message) => {
    const deb = await goodDeb()
    write(join(work, file), contentOf)
    expect(findViolations(deb).join('\n')).toContain(message)
  })

  // roadmap: REL1-AC18
  it.each([
    ['a directory everyone can write to', 'root/opt/Tarmind', 0o777, 'opt/Tarmind has mode 777'],
    ['a directory the group can write to', 'root/opt/Tarmind/resources', 0o775, 'opt/Tarmind/resources has mode 775'],
    ['a file the group can write to', 'root/opt/Tarmind/resources/LICENSE', 0o664, 'resources/LICENSE has mode 664'],
    ['a root directory everyone can write to', 'root', 0o777, '. has mode 777'],
  ])('[REL1-AC18] refuses %s', async (_name, file, mode, message) => {
    const deb = await goodDeb()
    chmodSync(join(work, file), mode)
    expect(findViolations(deb)).toEqual([expect.stringContaining(message)])
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] refuses an AppArmor profile that is not the reviewed one, and a .deb without it', async () => {
    const deb = await goodDeb()
    const profile = join(deb.app, 'resources', 'apparmor-profile')
    write(profile, maintainerScript('apparmor-profile.tpl').replace('userns,', 'userns,\n  capability,'))
    expect(findViolations(deb)).toEqual(['resources/apparmor-profile is not the reviewed profile'])
    rmSync(profile)
    expect(findViolations(deb)).toEqual(['resources/apparmor-profile is not the reviewed profile'])
  })

  // roadmap: REL1-AC18
  it.each(['etc/cron.d/x', 'usr/lib/x/true', 'opt/Tarmind/resources/.env', 'opt/Tarmind/resources/id_rsa', 'usr/share/applications/other'])('[REL1-AC18] refuses a file that is not named: %s', async (file) => {
    const deb = await goodDeb()
    write(join(deb.root, file), 'x')
    plainDirs(deb.root)
    expect(findViolations(deb).join('\n')).toContain(`${file} is not part of the package`)
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] refuses an empty directory that is not named, and any link in a .deb', async () => {
    const deb = await goodDeb()
    mkdirSync(join(deb.root, 'var'))
    symlinkSync('/tmp', join(deb.root, 'usr', 'share', 'applications', 'elsewhere'))
    plainDirs(deb.root)
    expect(findViolations(deb)).toEqual(['usr/share/applications/elsewhere is a link that the package must not hold', 'var is not part of the package'])
  })

  // roadmap: REL1-AC18
  it.each([
    ['a file of another user', listed('-rw-r--r--', 'dev/dev', './opt/Tarmind/resources.pak'), './opt/Tarmind/resources.pak belongs to dev/dev'],
    ['a directory of another group', listed('drwxr-xr-x', 'root/dev', './opt/'), './opt/ belongs to root/dev'],
    ['a setuid file', listed('-rwsr-xr-x', 'root/root', './opt/x'), './opt/x is -rwsr-xr-x'],
    ['a directory everyone can write to', listed('drwxrwxrwx', 'root/root', './opt/'), './opt/ is drwxrwxrwx'],
    ['a link', listed('lrwxrwxrwx', 'root/root', './usr/x -> /tmp'), './usr/x -> /tmp is lrwxrwxrwx'],
  ])('[REL1-AC18] refuses %s in the archive of a .deb', async (_name, line, message) => {
    const deb = await goodDeb()
    expect(findViolations({ ...deb, listing: listing + line })).toEqual([expect.stringContaining(message)])
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] refuses a .deb whose archive listing was not read', async () => {
    expect(findViolations({ ...(await goodDeb()), listing: '' })).toEqual(['the listing of the .deb archive is missing'])
  })

  // roadmap: REL1-AC18
  it('[REL1-AC18] lets an AppImage hold its two icon links and nothing that points elsewhere', async () => {
    const app = (await goodDeb()).app
    rmSync(join(app, 'resources', 'apparmor-profile'))
    write(join(app, 'AppRun'), readFileSync(join(repo, 'desktop/linux/AppRun')), 0o755)
    write(join(app, 'tarmind-desktop.desktop'), 'Exec=AppRun %U\n')
    write(join(app, 'usr/share/icons/hicolor/16x16/apps/tarmind-desktop.png'), 'icon')
    symlinkSync('usr/share/icons/hicolor/16x16/apps/tarmind-desktop.png', join(app, '.DirIcon'))
    plainDirs(app)
    const image = { kind: 'AppImage' as const, root: app, app, version, arch: 'amd64' }
    expect(findViolations(image)).toEqual([])
    symlinkSync('/etc/passwd', join(app, 'tarmind-desktop.png'))
    write(join(app, 'resources', '.env'), 'x')
    expect(findViolations(image)).toEqual(['resources/.env is not part of the package', 'tarmind-desktop.png is a link that the package must not hold'])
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
