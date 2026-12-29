// Which licenses of shipped software may be redistributed with Tarmind (REL1
// requirement 1). test/third-party-notices.test.ts applies it to the current
// dependencies and `npm run notices` refuses to write a file against it.
// Development-only packages are not shipped and not checked.

// SPDX IDs, matched exactly: an expression such as "(MIT OR GPL-3.0)" or a
// missing license needs a person to decide.
const accepted = ['0BSD', 'Apache-2.0', 'BSD-2-Clause', 'BSD-3-Clause', 'ISC', 'MIT'];

// Go modules declare no license ID, so a person reads the license file once and
// lists the module here. After an upgrade, read the diff of THIRD_PARTY_NOTICES.
const reviewedGoModules = new Map(Object.entries({
  'go.yaml.in/yaml/v3': ['MIT', 'Apache-2.0'],
  'golang.org/x/sys': ['BSD-3-Clause'],
  'golang.org/x/term': ['BSD-3-Clause'],
}));

/**
 * @param {{ name: string, license?: string }[]} npmPackages
 * @param {string[]} goModules module paths
 * @returns {string[]} one line for each dependency that may not be shipped
 */
export function licenseProblems(npmPackages, goModules) {
  const npm = npmPackages
    .filter(({ license }) => !accepted.includes(license ?? ''))
    .map(({ name, license }) => `npm package ${name}: license ${license ?? 'not stated'} is not accepted`);
  const go = goModules
    .filter((path) => !(reviewedGoModules.get(path) ?? ['not reviewed']).every((license) => accepted.includes(license)))
    .map((path) => `Go module ${path}: its license has not been reviewed`);
  return [...npm, ...go];
}
