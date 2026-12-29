'use strict'
// Desktop package (REL1 first step, #384, ADR-0030): an unsigned macOS arm64
// .dmg, built only by `make desktop-package` on an Apple silicon Mac. The
// sidecar comes from make (darwin/arm64, CGO_ENABLED=0, -trimpath, stamped with
// package.json's version) and lands in Contents/Resources/bin/tarmind, the
// only engine a packaged app runs (electron/sidecar.cjs). No publish target and
// no updater: nothing here uploads, and the app downloads nothing on its own.
// test/package-config.test.ts pins these rules.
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
  // LICENSES.chromium.html are put into Contents/Resources by electron-builder.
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
}
