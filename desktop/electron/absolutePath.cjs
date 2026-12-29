'use strict'
// Which paths main accepts as an agent program: exactly those the engine's
// `serve --<id>-bin` accepts as absolute.
const path = require('node:path')

// Mirrors Go's filepath.IsAbs: on Windows only a drive-letter or UNC path counts, so a
// rooted `\tools\codex.exe` (absolute to Node, not to the engine) is refused here.
const WINDOWS_ABSOLUTE = /^(?:[A-Za-z]:[\\/]|\\\\[^\\/]+[\\/]+[^\\/]+)/

function isAbsolutePath(value, platform) {
  return platform === 'win32' ? WINDOWS_ABSOLUTE.test(value) : path.posix.isAbsolute(value)
}

module.exports = { isAbsolutePath }
