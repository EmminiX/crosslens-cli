'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { launcherPkg } = require('./helpers');
const { index, tarName } = require('./packed/registry');

test('offline registry reads identities from scoped tarballs and rejects mismatched contents', (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'crosslens-registry-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  fs.mkdirSync(path.join(dir, 'package'));
  function pack(name, payload) {
    fs.writeFileSync(path.join(dir, 'package', 'package.json'), JSON.stringify(payload));
    execFileSync('tar', ['-czf', tarName(name), 'package/package.json'], { cwd: dir });
  }
  const scope = launcherPkg.author.toLowerCase().replace(' ', '-');
  assert.equal(tarName(launcherPkg.name), `${scope}-crosslens-${launcherPkg.version}.tgz`);
  for (const name of [launcherPkg.name, ...Object.keys(launcherPkg.optionalDependencies)]) {
    pack(name, { name, version: launcherPkg.version, description: 'from packed bytes' });
  }
  const packages = index(dir);
  assert.equal(packages.size, 6);
  assert.equal(packages.get(launcherPkg.name).description, 'from packed bytes');
  pack(launcherPkg.name, { name: 'other', version: launcherPkg.version });
  assert.throws(() => index(dir), /identity/);
});
