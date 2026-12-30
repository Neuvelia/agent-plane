'use strict'
// Prepares a copy of electron-builder's AppImage toolset without
// the shared libraries it would add to every AppImage (ADR-0098):
//   node linux/appimageTools.cjs DIRECTORY
// `make desktop-package-linux` points electron-builder at it (APPIMAGE_TOOLS_PATH).
// The launcher of this app sets no library path, so the libraries would never be
// loaded, and THIRD_PARTY_NOTICES does not cover them. The toolset is fetched and
// checked against its SHA-256 by electron-builder's own downloader.
const fs = require('node:fs')
const path = require('node:path')

const VERSION = require('../electron-builder.cjs').toolsets.appimage

async function prepare(destination, download) {
  // mksquashfs lies at the root of the toolset: its directory is the toolset.
  const tools = await download(VERSION)
  fs.rmSync(destination, { recursive: true, force: true })
  fs.cpSync(path.dirname(tools.mksquashfs), destination, { recursive: true, verbatimSymlinks: true })
  for (const arch of fs.readdirSync(path.join(destination, 'lib'))) {
    const libraries = path.join(destination, 'lib', arch)
    fs.rmSync(libraries, { recursive: true })
    fs.mkdirSync(libraries)
  }
}

// An internal function of the pinned electron-builder (package-config.test.ts
// loads it, so an upgrade that moves it fails there).
function downloadToolset(version) {
  const { getAppImageTools } = require('app-builder-lib/out/toolsets/linux')
  const { Arch } = require('builder-util')
  return getAppImageTools(version, Arch.x64)
}

if (require.main === module) {
  const destination = process.argv[2]
  if (!destination) throw new Error('usage: node linux/appimageTools.cjs DIRECTORY')
  delete process.env.APPIMAGE_TOOLS_PATH
  prepare(path.resolve(destination), downloadToolset).catch((err) => {
    console.error(err.message)
    process.exit(1)
  })
}

module.exports = { downloadToolset, prepare }
