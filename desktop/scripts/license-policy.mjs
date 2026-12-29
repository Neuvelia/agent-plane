import { createHash } from 'node:crypto';

// Which licenses of shipped software may be redistributed with Tarmind (REL1
// requirement 1). test/third-party-notices.test.ts applies it to the current
// dependencies and `npm run notices` refuses to write a file against it.
// Development-only packages are not shipped and not checked, except those in
// shippedDevDependencies.

// SPDX IDs, matched exactly: an expression such as "(MIT OR GPL-3.0)" or a
// missing license needs a person to decide.
const accepted = ['0BSD', 'Apache-2.0', 'BSD-2-Clause', 'BSD-3-Clause', 'ISC', 'MIT'];

// Development dependencies in package.json that the desktop package ships.
export const shippedDevDependencies = ['electron'];

// Go modules and fonts declare no license ID, so a person reads the text once
// and lists its hash here with the license it is. A text that is not here is
// refused, so an upgrade that changes a license needs a new reading.
const approvedTexts = new Map(Object.entries({
  '08c323783124ef61bfe5407c92aaf2a743a401593ea8d30acb2d215ee5b11777': 'BSD-3-Clause, the Go authors: Go, golang.org/x/sys, golang.org/x/term',
  '48d5e231f3dc5684c3da4b0b71f83e3738332c24d0a9b3eb0b8a86dd916f81b0': 'MIT and Apache-2.0, LICENSE and NOTICE of go.yaml.in/yaml/v3',
  'fcc1df11a034f4a93fab6615487ff38ab465e8b38cde4c404b61c523c120263c': 'OFL-1.1, the Geist font',
  '2e7866efd4bc5b1dc06ecb79cd4086dfc802313b0e66d819b9a213b473928001': 'OFL-1.1, the Geist Mono font',
}));

// The license file of each bundled font family.
const fontLicenses = new Map(Object.entries({
  geist: 'LICENSE-Geist.txt',
  'geist-mono': 'LICENSE-Geist-Mono.txt',
}));

// The part of a font file name after its family.
const fontSubset = /-(latin|latin-ext)-wght-normal\.woff2$/;

// Line breaks and spacing do not change a license.
const textHash = (text) => createHash('sha256').update(text.split(/\s+/).filter(Boolean).join(' ')).digest('hex');

/**
 * @param {{ name: string, license?: string }[]} packages
 * @returns {string[]} one line for each npm package that may not be shipped
 */
export function packageProblems(packages) {
  return packages
    .filter(({ license }) => !accepted.includes(license ?? ''))
    .map(({ name, license }) => `npm package ${name}: license ${license ?? 'not stated'} is not accepted`);
}

/**
 * @param {{ name: string, text: string }[]} texts
 * @returns {string[]} one line for each license text that nobody has approved
 */
export function textProblems(texts) {
  return texts
    .filter(({ text }) => !approvedTexts.has(textHash(text)))
    .map(({ name, text }) => `${name}: its license text is not approved (hash ${textHash(text)})`);
}

/**
 * @param {string[]} files every file name in the font directory
 * @returns {string[]} one line for each font without its license file
 */
export function fontProblems(files) {
  const licenses = [...fontLicenses.values()];
  return files
    .filter((file) => !licenses.includes(file))
    .filter((file) => !files.includes(fontLicenses.get(file.replace(fontSubset, '')) ?? ''))
    .map((file) => `bundled font ${file}: no license file is known for it`);
}
