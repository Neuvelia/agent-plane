'use strict'
// The rules package-contents.cjs applies to an unpacked Linux package. Pure
// apart from reading the given directories, so the tests run it on fixtures.
const fs = require('node:fs')
const path = require('node:path')
const { elfArch } = require('../linux/elf.cjs')

const repo = path.resolve(__dirname, '..', '..')
const ELECTRON_ARCH = { amd64: 'x64', arm64: 'arm64' }
// Electron's own, at the root of the app, and this repository's, beside the engine.
const ELECTRON_LICENSES = ['LICENSE.electron.txt', 'LICENSES.chromium.html']
const OWN_LICENSES = ['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES']
const SANDBOX_OFF = /--(no-sandbox|no-zygote|disable-[a-z-]*sandbox)/

// Nothing but what is named here lies in a package. A new file of an Electron
// upgrade fails the check until somebody has named it.
const ELECTRON_FILES = [
  ...ELECTRON_LICENSES,
  'chrome-sandbox',
  'chrome_100_percent.pak',
  'chrome_200_percent.pak',
  'chrome_crashpad_handler',
  'icudtl.dat',
  'libffmpeg.so',
  'libvk_swiftshader.so',
  'libvulkan.so.1',
  'resources.pak',
  'snapshot_blob.bin',
  'v8_context_snapshot.bin',
  'vk_swiftshader_icd.json',
]
const OWN_FILES = ['tarmind-desktop', 'resources/app.asar', 'resources/bin/tarmind', ...OWN_LICENSES.map((name) => `resources/${name}`)]
const APP_FILES = new Set([...ELECTRON_FILES, ...OWN_FILES])
const LOCALE = /^locales\/[a-z]{2,3}(-([A-Z]{2}|419))?\.pak$/
const ICON = /^usr\/share\/icons\/hicolor\/\d+x\d+\/apps\/tarmind-desktop\.png$/
const ICON_DIRS = 'usr(/share(/icons(/hicolor(/\\d+x\\d+(/apps)?)?)?)?)?'
const APP_DIRS = 'locales|resources(/bin)?'

const appFile = (name) => APP_FILES.has(name) || LOCALE.test(name)

// What each format holds, relative to the root of its content.
const LAYOUT = {
  deb: {
    file: (name) =>
      ['usr/share/applications/tarmind-desktop.desktop', 'usr/share/doc/tarmind-desktop/changelog.gz', 'usr/share/doc/tarmind-desktop/copyright'].includes(name) ||
      ICON.test(name) ||
      (name.startsWith('opt/Tarmind/') && (appFile(name.slice('opt/Tarmind/'.length)) || name === 'opt/Tarmind/resources/apparmor-profile')),
    dir: new RegExp(`^(opt(/Tarmind(/(${APP_DIRS}))?)?|usr/share/(applications|doc(/tarmind-desktop)?)|${ICON_DIRS})$`),
    links: [],
  },
  AppImage: {
    file: (name) => appFile(name) || ICON.test(name) || ['AppRun', 'tarmind-desktop.desktop'].includes(name),
    dir: new RegExp(`^(${APP_DIRS}|${ICON_DIRS})$`),
    // The icon of the image, each a relative link to one of the icons.
    links: ['.DirIcon', 'tarmind-desktop.png'],
  },
}

// Its own walk: a recursive readdir follows a link to a directory out of the package.
function names(root, dir = '') {
  return fs.readdirSync(path.join(root, dir), { withFileTypes: true }).flatMap((entry) => {
    const name = path.join(dir, entry.name)
    return entry.isDirectory() ? [name, ...names(root, name)] : [name]
  })
}

/** Everything under root: relative path, permission bits, size and kind. */
function listEntries(root) {
  return names(root)
    .sort()
    .map((name) => ({ path: name, stat: fs.lstatSync(path.join(root, name)) }))
    .map(({ path: name, stat }) => ({ path: name, mode: stat.mode & 0o7777, size: stat.size, link: stat.isSymbolicLink(), dir: stat.isDirectory() }))
}

/** Every file and link under root. */
const listFiles = (root) => listEntries(root).filter((entry) => !entry.dir)

// An AppImage is its runtime, an ELF file that ends with its section headers,
// followed by the file system.
function squashfsOffset(file) {
  const header = Buffer.alloc(64)
  const fd = fs.openSync(file, 'r')
  try {
    fs.readSync(fd, header, 0, header.length, 0)
  } finally {
    fs.closeSync(fd)
  }
  return Number(header.readBigUInt64LE(40)) + header.readUInt16LE(58) * header.readUInt16LE(60)
}

const content = (file) => (fs.existsSync(file) ? fs.readFileSync(file) : null)

function licenseViolations(app) {
  const own = OWN_LICENSES.filter((name) => !content(path.join(app, 'resources', name))?.equals(fs.readFileSync(path.join(repo, name))))
  const electron = ELECTRON_LICENSES.filter((name) => !content(path.join(app, name))?.length)
  const fonts = content(path.join(app, 'resources', 'THIRD_PARTY_NOTICES'))?.includes('Geist') ? [] : ['the Geist font licenses']
  return [...own.map((n) => `resources/${n} is missing or is not the repository's`), ...electron.map((n) => `${n} is missing`), ...fonts.map((n) => `${n} are missing`)]
}

function binaryViolations(app, arch) {
  return ['tarmind-desktop', path.join('resources', 'bin', 'tarmind')].flatMap((name) => {
    const file = path.join(app, name)
    const found = fs.existsSync(file) ? elfArch(file) : 'missing'
    return found === ELECTRON_ARCH[arch] ? [] : [`${name} is ${found}, the package is for ${arch}`]
  })
}

function modeViolations(root) {
  return [{ path: '.', mode: fs.statSync(root).mode & 0o7777 }, ...listEntries(root)]
    .filter((f) => !f.link && f.mode & 0o6022)
    .map((f) => `${f.path} has mode ${f.mode.toString(8)}: setuid, setgid or writable by group or everyone`)
}

function layoutViolations(root, kind) {
  const layout = LAYOUT[kind]
  return listEntries(root).flatMap((entry) => {
    if (entry.link) {
      const allowed = layout.links.includes(entry.path) && ICON.test(fs.readlinkSync(path.join(root, entry.path)))
      return allowed ? [] : [`${entry.path} is a link that the package must not hold`]
    }
    const listed = entry.dir ? layout.dir.test(entry.path) : layout.file(entry.path)
    return listed ? [] : [`${entry.path} is not part of the package`]
  })
}

// What `dpkg-deb -c` lists: the owners and modes dpkg gives the files. Unpacking
// as an ordinary user loses the owners, so they are read from the archive.
function archiveViolations(listing) {
  if (!listing?.trim()) return ['the listing of the .deb archive is missing']
  return listing
    .split('\n')
    .filter(Boolean)
    .flatMap((line) => {
      const [mode, owner, , , , ...name] = line.split(/\s+/)
      const violations = ['root/root', '0/0'].includes(owner) ? [] : [`${name.join(' ')} belongs to ${owner}, not to root`]
      const open = /[sS]/.test(mode) || mode[5] === 'w' || mode[8] === 'w'
      if (open || !/^[d-]/.test(mode)) violations.push(`${name.join(' ')} is ${mode} in the archive`)
      return violations
    })
}

// What starts the app, or runs as root when a .deb is installed.
function startFiles(unpacked) {
  const { root, app, control, kind } = unpacked
  const desktop = kind === 'deb' ? path.join(root, 'usr', 'share', 'applications') : root
  const entries = fs.existsSync(desktop) ? fs.readdirSync(desktop).filter((n) => n.endsWith('.desktop')).map((n) => path.join(desktop, n)) : []
  const scripts = kind === 'deb' ? ['preinst', 'postinst', 'prerm', 'postrm'].map((n) => path.join(control, n)) : [path.join(app, 'AppRun')]
  return { entries, scripts: scripts.filter((f) => fs.existsSync(f)) }
}

function sandboxViolations(unpacked) {
  const { entries, scripts } = startFiles(unpacked)
  const missing = entries.length === 1 ? [] : [`${entries.length} .desktop files instead of one`]
  const off = [...entries, ...scripts].filter((f) => SANDBOX_OFF.test(fs.readFileSync(f, 'utf8'))).map((f) => `${path.basename(f)} switches the sandbox off`)
  return [...missing, ...off]
}

// electron-builder's own scripts and AppArmor profile, filled in; the templates
// are pinned by hash in package-config.test.ts, so what root runs and loads has
// been read.
function maintainerScript(template) {
  const text = fs.readFileSync(path.join(repo, 'desktop', 'node_modules', 'app-builder-lib', 'templates', 'linux', template), 'utf8')
  return text.replaceAll('${executable}', 'tarmind-desktop').replaceAll('${sanitizedProductName}', 'Tarmind')
}

function debViolations({ control, app, version, arch, listing }) {
  const fields = fs.readFileSync(path.join(control, 'control'), 'utf8')
  const scripts = fs.readdirSync(control).filter((n) => !['control', 'md5sums'].includes(n)).sort()
  const violations = scripts.join() === 'postinst,postrm' ? [] : [`control scripts are ${scripts.join(', ')}`]
  for (const [name, template] of [['postinst', 'after-install.tpl'], ['postrm', 'after-remove.tpl']]) {
    if (content(path.join(control, name))?.toString() !== maintainerScript(template)) violations.push(`${name} is not the reviewed script`)
  }
  // postinst copies this file to /etc/apparmor.d and loads it.
  if (content(path.join(app, 'resources', 'apparmor-profile'))?.toString() !== maintainerScript('apparmor-profile.tpl')) {
    violations.push('resources/apparmor-profile is not the reviewed profile')
  }
  // dpkg-deb -e supplies the actual control file. Debian field names are
  // case-insensitive. A second occurrence must not hide a conflicting value.
  const expected = { Package: require('../package.json').name, Version: version.replaceAll('-', '~'), Architecture: arch }
  const lines = fields.split(/\r?\n/)
  for (const [name, value] of Object.entries(expected)) {
    const matches = lines.filter((line) => line.toLowerCase().startsWith(name.toLowerCase() + ':'))
    if (matches.length !== 1 || matches[0].slice(name.length + 1).trim() !== value) {
      violations.push(`control must contain exactly one "${name}: ${value}"`)
    }
  }
  return [...violations, ...archiveViolations(listing)]
}

function appImageViolations({ app }) {
  const violations = []
  if (!content(path.join(app, 'AppRun'))?.equals(fs.readFileSync(path.join(repo, 'desktop', 'linux', 'AppRun')))) violations.push('AppRun is not desktop/linux/AppRun')
  if (listFiles(app).some((f) => f.path.startsWith(path.join('usr', 'lib') + path.sep))) violations.push('usr/lib holds libraries that no notice covers')
  return violations
}

function asarViolations(app, version) {
  const asar = require('@electron/asar')
  const archive = path.join(app, 'resources', 'app.asar')
  if (!fs.existsSync(archive)) return ['resources/app.asar is missing']
  const packaged = JSON.parse(asar.extractFile(archive, 'package.json').toString()).version
  const stray = asar.listPackage(archive).filter((p) => /\.map$|\.d\.cts$|^\/(src|test|e2e|linux|node_modules|storybook-static|\.storybook)(\/|$)/.test(p))
  return [...(packaged === version ? [] : [`app.asar is version ${packaged}, the file name says ${version}`]), ...stray.map((p) => `app.asar holds ${p}`)]
}

/** Every rule the unpacked package breaks; empty when it is as it must be. */
function findViolations(unpacked) {
  const { kind, root, app, version, arch } = unpacked
  return [
    ...licenseViolations(app),
    ...binaryViolations(app, arch),
    ...modeViolations(root),
    ...layoutViolations(root, kind),
    ...sandboxViolations(unpacked),
    ...asarViolations(app, version),
    ...(kind === 'deb' ? debViolations(unpacked) : appImageViolations(unpacked)),
  ]
}

module.exports = { findViolations, listFiles, maintainerScript, squashfsOffset }
