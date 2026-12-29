'use strict'
// electron-builder afterPack hook for the Linux packages (ADR-0098).
const fs = require('node:fs')
const path = require('node:path')
const { elfArch } = require('./elf.cjs')

// electron-builder's Arch numbers of the two architectures that are built.
const ARCH_NAMES = { 1: 'x64', 3: 'arm64' }

// The sidecar is built by make for one architecture and copied from one path, so
// a leftover of another build would otherwise be packaged without a word.
function checkSidecar(appOutDir, arch) {
  const wanted = ARCH_NAMES[arch]
  const found = elfArch(path.join(appOutDir, 'resources', 'bin', 'tarmind'))
  if (!wanted || found !== wanted) {
    throw new Error(`the sidecar in release-sidecar is ${found}, but the package is ${wanted ?? `architecture ${arch}`}: build it with "make desktop-package-linux"`)
  }
}

const chmodPlain = (file) => fs.chmodSync(file, fs.statSync(file).mode & 0o111 ? 0o755 : 0o644)

// A copied file keeps the mode it has in the checkout, which follows the umask of
// whoever cloned it, so a package built elsewhere would differ.
function normaliseModes(dir) {
  fs.chmodSync(dir, 0o755)
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const file = path.join(dir, entry.name)
    if (entry.isDirectory()) normaliseModes(file)
    else if (entry.isFile()) chmodPlain(file)
  }
}

module.exports = async function afterPack(context) {
  if (context.electronPlatformName !== 'linux') return
  checkSidecar(context.appOutDir, context.arch)
  // electron-builder writes its own AppRun first and copies the app over it, so
  // this file is the launcher of the AppImage. Its own one can switch the
  // Chromium sandbox off, and it has no option against that.
  if (context.targets.some((target) => target.name === 'appImage')) {
    const appRun = path.join(context.appOutDir, 'AppRun')
    fs.copyFileSync(path.join(__dirname, 'AppRun'), appRun)
    fs.chmodSync(appRun, 0o755)
  }
  normaliseModes(context.appOutDir)
  // Copied into a package straight from the checkout, after this hook.
  const { projectDir } = context.packager
  const icons = path.join(projectDir, 'build', 'icons')
  for (const file of [...fs.readdirSync(icons).map((name) => path.join(icons, name)), path.join(projectDir, '..', 'NOTICE')]) chmodPlain(file)
}
