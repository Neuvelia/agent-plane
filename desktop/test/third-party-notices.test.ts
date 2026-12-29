// THIRD_PARTY_NOTICES must name every dependency at its current version and hold
// the installed license texts of the npm packages and fonts.
import { readFileSync, readdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { licenseProblems } from '../scripts/license-policy.mjs';

const desktop = resolve(__dirname, '..');
const read = (path: string) => readFileSync(resolve(desktop, path), 'utf8').replace(/\r\n/g, '\n');
const notices = read('../THIRD_PARTY_NOTICES');
const licenses = (dir: string) =>
  readdirSync(resolve(desktop, dir))
    .filter((name) => /^(licen[sc]e|copying|notice)/i.test(name))
    .sort();
const text = (path: string) => read(path).trim();
const rule = '-'.repeat(78);
const hasEntry = (title: string, body: string) => notices.includes(`${title}\n${rule}\n\n${body}\n`);
const lock = JSON.parse(read('package-lock.json')) as {
  packages: Record<string, { dev?: boolean; version: string; license?: string }>;
};
const shipped = Object.entries(lock.packages)
  .filter(([path, meta]) => path !== '' && !meta.dev)
  .map(([path, meta]) => ({ path, name: path.split('node_modules/').pop(), ...meta }));
const requiredModules = [...read('../go.mod').matchAll(/^\s+([a-z][\w./-]+) (v\S+)/gm)];
const listed = (prefix: string) =>
  [...notices.matchAll(new RegExp(`^${prefix} (\\S+ \\S+)`, 'gm'))].map((match) => match[1]).sort();

describe('third-party notices [REL1-AC8]', () => {
  it('lists the Go modules go.mod requires', () => {
    const required = requiredModules.map((m) => `${m[1]} ${m[2]}`);
    expect(required.length).toBeGreaterThan(0);
    expect(listed('Go module')).toEqual(required.sort());
  });

  it('lists the production npm packages of the lock file', () => {
    expect(listed('npm package')).toEqual(shipped.map((p) => `${p.name} ${p.version}`).sort());
  });

  it('holds the installed license text of every npm package', () => {
    const differing = shipped.filter((p) => {
      const body = licenses(p.path).map((file) => text(`${p.path}/${file}`)).join('\n\n');
      return body === '' || !hasEntry(`npm package ${p.name} ${p.version} (${p.license})`, body);
    });
    expect(differing.map((p) => p.name)).toEqual([]);
  });

  it('holds the license text of every bundled font', () => {
    const fonts = licenses('src/design/fonts');
    expect(fonts.length).toBeGreaterThan(0);
    const differing = fonts.filter((file) => !hasEntry(`Bundled font: ${file}`, text(`src/design/fonts/${file}`)));
    expect(differing).toEqual([]);
  });
});

describe('licenses of shipped software [REL1-AC16]', () => {
  it('accepts every dependency of today', () => {
    expect(licenseProblems(shipped.map((p) => ({ name: p.path, license: p.license })), requiredModules.map((m) => String(m[1])))).toEqual([]);
  });

  it('refuses a license that is not accepted, a missing one and an expression', () => {
    const problems = licenseProblems(
      [
        { name: 'fine', license: 'MIT' },
        { name: 'copyleft', license: 'GPL-3.0-only' },
        { name: 'silent' },
        { name: 'choice', license: '(MIT OR GPL-3.0-only)' },
      ],
      ['golang.org/x/sys', 'example.com/new', 'constructor'],
    );
    expect(problems).toEqual([
      'npm package copyleft: license GPL-3.0-only is not accepted',
      'npm package silent: license not stated is not accepted',
      'npm package choice: license (MIT OR GPL-3.0-only) is not accepted',
      'Go module example.com/new: its license has not been reviewed',
      'Go module constructor: its license has not been reviewed',
    ]);
  });

  it('puts the full Apache License 2.0 into the notices', () => {
    const apache = text('scripts/Apache-2.0.txt');
    expect(apache).toContain('TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION');
    expect(hasEntry('Apache License 2.0, for the parts named above', apache)).toBe(true);
  });
});
