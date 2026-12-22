'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { readJSON, launcherPkg, launcherDir, platformsDir } = require('./helpers');

const launcher = '@' + launcherPkg.author.toLowerCase().replace(' ', '-') + '/crosslens';
const TARGETS = {
  [launcher + '-linux-x64']: { os: 'linux', cpu: 'x64' },
  [launcher + '-linux-arm64']: { os: 'linux', cpu: 'arm64' },
  [launcher + '-darwin-x64']: { os: 'darwin', cpu: 'x64' },
  [launcher + '-darwin-arm64']: { os: 'darwin', cpu: 'arm64' },
  [launcher + '-win32-x64']: { os: 'win32', cpu: 'x64' },
};
const NOTICES = ['LICENSE', 'NOTICE', 'THIRD_PARTY.md', 'THIRD_PARTY_NOTICES', 'third_party/'];
const NO_SCRIPT = ['preinstall', 'install', 'postinstall', 'prepare', 'prepublish', 'prepack'];

function templates() {
  return fs.readdirSync(platformsDir).map((d) => readJSON(path.join(platformsDir, d, 'package.json')));
}

test('templates: one launcher and five platform packages, pinned to the launcher version', () => {
  assert.equal(launcherPkg.name, launcher);
  assert.deepEqual(Object.keys(launcherPkg.optionalDependencies).sort(), Object.keys(TARGETS).sort());
  for (const [name, want] of Object.entries(launcherPkg.optionalDependencies)) {
    assert.equal(want, launcherPkg.version, `${name} is pinned to exactly the launcher version`);
  }
  const all = templates();
  assert.equal(all.length, 5);
  for (const pkg of all) {
    const want = TARGETS[pkg.name];
    assert.ok(want, `unexpected package ${pkg.name}`);
    assert.deepEqual(pkg.os, [want.os]);
    assert.deepEqual(pkg.cpu, [want.cpu]);
    assert.equal(pkg.version, launcherPkg.version);
    assert.equal(pkg.license, 'Apache-2.0');
    assert.deepEqual(pkg.files, ['bin/', ...NOTICES]);
  }
});

test('templates: no script of any kind, no dependency but the pinned platform packages', () => {
  for (const pkg of [launcherPkg, ...templates()]) {
    assert.equal(pkg.repository, 'github:EmminiX/crosslens-cli');
    assert.equal(pkg.private, undefined, `${pkg.name} can be published`);
    assert.deepEqual(pkg.publishConfig, { access: 'public' }, `${pkg.name} publishes publicly, nothing else`);
    assert.equal(pkg.scripts, undefined, `${pkg.name} has no scripts`);
    for (const s of NO_SCRIPT) assert.equal(pkg.scripts?.[s], undefined);
    assert.equal(pkg.dependencies, undefined);
    assert.equal(pkg.devDependencies, undefined);
  }
});

test('templates: the launcher declares the script and packed trust manifest', () => {
  assert.deepEqual(launcherPkg.files, ['crosslens.js', 'integrity.json', ...NOTICES]);
  assert.deepEqual(launcherPkg.bin, { crosslens: 'crosslens.js' });
  // npm packs the README automatically. pack.sh generates the integrity file from signed provenance.
  const shipped = fs.readdirSync(launcherDir).filter((f) => !['package.json', 'README.md'].includes(f));
  assert.deepEqual(shipped, ['crosslens.js']);
});

test('templates: every package page says how it is installed', () => {
  const readme = fs.readFileSync(path.join(launcherDir, 'README.md'), 'utf8');
  assert.ok(readme.includes(`\nnpm install -g ${launcher} && crosslens version\n`));
  assert.ok(readme.includes(`Node.js ${launcherPkg.engines.node.replace('>=', '')} or later`));
  for (const d of fs.readdirSync(platformsDir)) {
    assert.match(fs.readFileSync(path.join(platformsDir, d, 'README.md'), 'utf8'), /installed by the main crosslens package/);
  }
});
