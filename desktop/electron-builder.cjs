'use strict'
// Desktop package (REL1 first step, #384, ADR-0030): an unsigned macOS arm64
// .dmg, built only by `make desktop-package` on an Apple silicon Mac. The
// sidecar comes from make (darwin/arm64, CGO_ENABLED=0, -trimpath, stamped with
// package.json's version) and lands in Contents/Resources/bin/agentplane, the
// only engine a packaged app runs (electron/sidecar.cjs). No publish target and
// no updater: nothing here uploads, and the app downloads nothing on its own.
// test/package-config.test.ts pins these rules.
module.exports = {
  appId: 'run.tarmind.desktop',
  productName: 'AgentPlane',
  directories: { output: 'release', buildResources: 'build' },
  // Only Electron main, the built renderer and the Linux window icon enter
  // app.asar: no sources, typings, tests, e2e, Storybook, source maps or
  // node_modules (the renderer bundle already holds its dependencies).
  files: ['package.json', 'electron/*.cjs', 'electron/*.json', 'dist/**', 'build/icons/512x512.png', '!**/*.map', '!node_modules/**'],
  extraResources: [{ from: 'release-sidecar/agentplane', to: 'bin/agentplane' }],
  asar: true,
  npmRebuild: false,
  publish: null,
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
