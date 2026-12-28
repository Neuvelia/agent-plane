// THIRD_PARTY_NOTICES must name every shipped dependency at its current version.
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

const desktop = resolve(__dirname, '..');
const read = (path: string) => readFileSync(resolve(desktop, path), 'utf8').replace(/\r\n/g, '\n');
const notices = read('../THIRD_PARTY_NOTICES');
const listed = (prefix: string) =>
  [...notices.matchAll(new RegExp(`^${prefix} (\\S+ \\S+)`, 'gm'))].map((match) => match[1]).sort();

describe('third-party notices', () => {
  it('lists the Go modules go.mod requires', () => {
    const required = [...read('../go.mod').matchAll(/^\s+([a-z][\w./-]+) (v\S+)/gm)].map((m) => `${m[1]} ${m[2]}`);
    expect(required.length).toBeGreaterThan(0);
    expect(listed('Go module')).toEqual(required.sort());
  });

  it('lists the production npm packages of the lock file', () => {
    const lock = JSON.parse(read('package-lock.json')) as {
      packages: Record<string, { dev?: boolean; version: string }>;
    };
    const shipped = Object.entries(lock.packages)
      .filter(([path, meta]) => path !== '' && !meta.dev)
      .map(([path, meta]) => `${path.split('node_modules/').pop()} ${meta.version}`);
    expect(listed('npm package')).toEqual(shipped.sort());
  });
});
