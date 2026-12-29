'use strict'
// Desktop packages (REL1, ADR-0030, ADR-0098), all unsigned: a macOS arm64 .dmg
// (`make desktop-package`, on an Apple silicon Mac) and Linux AppImage and .deb
// for amd64 and arm64 (`make desktop-package-linux ARCH=...`). make builds the
// sidecar for the same target (CGO_ENABLED=0, -trimpath, stamped with the app's
// version) into release-sidecar/tarmind, and it lands in <resources>/bin/tarmind,
// the only engine a packaged app runs (electron/sidecar.cjs). No publish target
// and no updater: nothing here uploads, and the app downloads nothing on its own.
// test/package-config.test.ts pins these rules.

const path = require('node:path')

// One name for both Linux formats, with the architecture names of the CLI
// archives. The Makefile sets TARMIND_ARCH to the one architecture it builds.
// Where Debian keeps the copyright of a package: the repository's NOTICE, which
// names the license; its full text and the third parties' are in the app.
const debCopyright = `${path.join(__dirname, '..', 'NOTICE')}=/usr/share/doc/tarmind-desktop/copyright`

const linuxArtifactName = 'tarmind-desktop-${version}-linux-${env.TARMIND_ARCH}.${ext}'

module.exports = {
  appId: 'run.tarmind.desktop',
  productName: 'Tarmind',
  directories: { output: 'release', buildResources: 'build' },
  // Only Electron main, the built renderer and the Linux window icon enter
  // app.asar: no sources, typings, tests, e2e, Storybook, source maps or
  // node_modules (the renderer bundle already holds its dependencies).
  files: ['package.json', 'electron/*.cjs', 'electron/*.json', 'dist/**', 'build/icons/512x512.png', '!**/*.map', '!node_modules/**'],
  // Beside the engine, the licenses the package is distributed under (REL1
  // requirement 1). Electron's own LICENSE (as LICENSE.electron.txt) and
  // LICENSES.chromium.html are put into the package by electron-builder.
  extraResources: [
    { from: 'release-sidecar/tarmind', to: 'bin/tarmind' },
    { from: '../LICENSE', to: 'LICENSE' },
    { from: '../NOTICE', to: 'NOTICE' },
    { from: '../THIRD_PARTY_NOTICES', to: 'THIRD_PARTY_NOTICES' },
  ],
  asar: true,
  npmRebuild: false,
  publish: null,
  // The binary only runs this app: it is not a Node interpreter, takes no
  // NODE_OPTIONS or --inspect switch and loads code from app.asar only, checked
  // against the hash electron-builder records (macOS and Windows; Electron has no
  // such check on Linux). Nothing in the app needs ELECTRON_RUN_AS_NODE: main
  // starts the Go sidecar and uses no child_process.fork (ADR-0030). Cookie
  // encryption stays off: the app sets no cookies, and on macOS it would ask for
  // the keychain.
  electronFuses: {
    runAsNode: false,
    enableNodeOptionsEnvironmentVariable: false,
    enableNodeCliInspectArguments: false,
    enableEmbeddedAsarIntegrityValidation: true,
    onlyLoadAppFromAsar: true,
  },
  mac: {
    target: [{ target: 'dmg', arch: ['arm64'] }],
    category: 'public.app-category.developer-tools',
    icon: 'build/icon.icns',
    // Ad-hoc signature only ('-'): Apple silicon runs no unsigned code. No
    // Developer ID and no notarization yet (ADR-0030 decision 7).
    identity: '-',
    hardenedRuntime: false,
    notarize: false,
  },
  dmg: { artifactName: '${productName}-${version}-${arch}.${ext}' },
  // Linux only (the hook returns at once elsewhere): checks the sidecar's
  // architecture and replaces the generated AppImage launcher.
  afterPack: './linux/afterPack.cjs',
  linux: {
    target: [
      { target: 'AppImage', arch: ['x64', 'arm64'] },
      { target: 'deb', arch: ['x64', 'arm64'] },
    ],
    // Never `tarmind`: that is the command line tool in /usr/bin.
    executableName: 'tarmind-desktop',
    // The .desktop file is named after package.json's desktopName, which is
    // also the window class Electron reports, so a desktop groups the windows.
    syncDesktopName: true,
    category: 'Development',
    icon: 'build/icons',
    maintainer: 'NEUVELIA sp. z o.o. <hello@neuvelia.com>',
    vendor: 'NEUVELIA sp. z o.o.',
    synopsis: 'Local execution and control plane for AI coding agents',
    description: 'Runs and records graphs of agents and tools on this computer. Source-available under the PolyForm Noncommercial License 1.0.0.',
  },
  // The static AppImage runtime needs no libfuse2 on the user's system, and with
  // it electron-builder adds no sandbox switch to the launcher (ADR-0098).
  toolsets: { appimage: '1.0.3' },
  appImage: { artifactName: linuxArtifactName },
  deb: {
    artifactName: linuxArtifactName,
    packageName: 'tarmind-desktop',
    packageCategory: 'devel',
    // Nothing else: an option of fpm can add a script that runs as root.
    fpm: [debCopyright],
    // What the Electron 45 binary links or loads, under the names of Debian and
    // Ubuntu. The maintainer scripts are electron-builder's own, pinned by hash.
    depends: [
      'libasound2 | libasound2t64',
      'libatspi2.0-0 | libatspi2.0-0t64',
      'libgbm1',
      'libgtk-3-0 | libgtk-3-0t64',
      'libnotify4',
      'libnss3',
      'libsecret-1-0',
      'libuuid1',
      'libxss1',
      'libxtst6',
      'xdg-utils',
    ],
    // The engine works on Git repositories; Git stays the user's own (REL1).
    recommends: ['git'],
  },
}
