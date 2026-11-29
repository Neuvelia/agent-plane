'use strict'
const path = require('node:path')

const buildDir = path.join(__dirname, '..', 'build')

// Fixed, in-repo icon files only (F2.5a, #242); no input ever selects a path.
// macOS ignores the BrowserWindow icon, so it gets the Dock icon instead.
function windowIconPath(platform) {
  if (platform === 'win32') return path.join(buildDir, 'icon.ico')
  if (platform === 'linux') return path.join(buildDir, 'icons', '512x512.png')
  return undefined
}

function dockIconPath(platform) {
  return platform === 'darwin' ? path.join(buildDir, 'icon.png') : undefined
}

module.exports = { windowIconPath, dockIconPath }
