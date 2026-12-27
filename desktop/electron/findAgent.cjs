'use strict'
// "Connect" for an agent already installed (F2.14 requirement 1a, ADR-0088):
// main looks the adapter's command up in the directories of the PATH it gives
// the engine, by stat only, and asks the person to confirm the path it found.
// Nothing is run here, nothing is logged, and the path stays in this process.
const fs = require('node:fs')
const path = require('node:path')

/** Agent adapters run only on these systems (ADR-0010). */
const PLATFORMS = ['linux', 'darwin']

/**
 * The first regular executable file named `command` in an absolute directory of
 * env.PATH, or null. Empty and relative entries are skipped, so nothing is
 * found relative to the working directory. deps.stat is replaceable in tests.
 */
function findOnPath(command, { env, platform, stat = fs.statSync }) {
  if (!PLATFORMS.includes(platform)) return null
  for (const dir of String(env.PATH ?? '').split(':')) {
    if (!path.posix.isAbsolute(dir)) continue
    const candidate = path.posix.join(dir, command)
    try {
      const info = stat(candidate)
      if (info.isFile() && (info.mode & 0o111) !== 0) return candidate
    } catch {
      // not in this directory, or not readable: try the next one
    }
  }
  return null
}

// Main's dialogs cannot read the renderer's catalogue, so these texts live here
// in both languages, chosen by the system language.
const TEXT = {
  en: {
    cancel: 'Cancel',
    connect: 'Connect',
    message: (name) => `Connect ${name}?`,
    detail: (file) => `The app found this program on your computer:\n\n${file}\n\nIf you connect it, the app will run it to check that it works, and again when your graphs use this agent.`,
  },
  pl: {
    cancel: 'Anuluj',
    connect: 'Podłącz',
    message: (name) => `Podłączyć ${name}?`,
    detail: (file) => `Aplikacja znalazła na tym komputerze taki program:\n\n${file}\n\nPo podłączeniu aplikacja uruchomi go, żeby sprawdzić, czy działa, a potem wtedy, gdy graf użyje tego agenta.`,
  },
}

/** Options of the native confirmation. Cancel is the default; button CONFIRM is the only one that saves. */
function connectDialog(name, file, locale) {
  const text = String(locale).toLowerCase().startsWith('pl') ? TEXT.pl : TEXT.en
  return { type: 'question', buttons: [text.cancel, text.connect], defaultId: 0, cancelId: 0, noLink: true, message: text.message(name), detail: text.detail(file) }
}

module.exports = { findOnPath, connectDialog, CONFIRM: 1 }
