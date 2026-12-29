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

/** Every file and link under root: relative path, permission bits and size. */
function listFiles(root) {
  return fs
    .readdirSync(root, { recursive: true })
    .map(String)
    .sort()
    .map((name) => ({ path: name, stat: fs.lstatSync(path.join(root, name)) }))
    .filter(({ stat }) => !stat.isDirectory())
    .map(({ path: name, stat }) => ({ path: name, mode: stat.mode & 0o7777, size: stat.size, link: stat.isSymbolicLink() }))
}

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
  return listFiles(root)
    .filter((f) => !f.link && f.mode & 0o6002)
    .map((f) => `${f.path} has mode ${f.mode.toString(8)}: setuid, setgid or writable by everyone`)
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

// electron-builder's own scripts, filled in; the templates are pinned by hash in
// package-config.test.ts, so what runs as root has been read.
function maintainerScript(template) {
  const text = fs.readFileSync(path.join(repo, 'desktop', 'node_modules', 'app-builder-lib', 'templates', 'linux', template), 'utf8')
  return text.replaceAll('${executable}', 'tarmind-desktop').replaceAll('${sanitizedProductName}', 'Tarmind')
}

function debViolations({ control, version }) {
  const fields = fs.readFileSync(path.join(control, 'control'), 'utf8')
  const scripts = fs.readdirSync(control).filter((n) => !['control', 'md5sums'].includes(n)).sort()
  const violations = scripts.join() === 'postinst,postrm' ? [] : [`control scripts are ${scripts.join(', ')}`]
  for (const [name, template] of [['postinst', 'after-install.tpl'], ['postrm', 'after-remove.tpl']]) {
    if (content(path.join(control, name))?.toString() !== maintainerScript(template)) violations.push(`${name} is not the reviewed script`)
  }
  for (const line of ['Package: tarmind-desktop', `Version: ${version.replaceAll('-', '~')}`]) {
    if (!fields.split('\n').includes(line)) violations.push(`control has no "${line}"`)
  }
  return violations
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
    ...sandboxViolations(unpacked),
    ...asarViolations(app, version),
    ...(kind === 'deb' ? debViolations(unpacked) : appImageViolations(unpacked)),
  ]
}

module.exports = { findViolations, listFiles, maintainerScript, squashfsOffset }
