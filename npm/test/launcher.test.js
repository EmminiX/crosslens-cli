'use strict';
// The six behaviours the M10 gate names, plus the rule that the binary is found only inside the
// launcher's own package tree. Offline: the binary is a script this file writes.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { make, run, installBinary, writeIntegrity, hostTemplate, launcherPkg } = require('./helpers');

// Exit code of every refusal by the launcher itself. spec.md 7.2 uses 0 to 9, and 128 plus a signal
// number is what a signalled binary gives, so 70 is a code no binary run produces.
const REFUSED = 70;

const skip = process.platform === 'win32' ? 'the fake binary is a shell script' : false;

test('launcher: normal start passes arguments and standard streams through unchanged', { skip }, async () => {
  const t = make();
  const odd = ['a b', '--flag=x y', '', '$HOME', "it's", '-', '--'];
  const r = await run(t, ['args', ...odd]);
  assert.equal(r.code, 0);
  assert.equal(r.out, odd.join('\n') + '\n');
  assert.equal(r.err, '');
  const c = await run(t, ['cat'], { stdin: 'line one\nline two\n' });
  assert.equal(c.code, 0);
  assert.equal(c.out, 'line one\nline two\n');
});

test('launcher: omitted optional dependency names the package without live install links', { skip }, async () => {
  const t = make({ platform: 'missing' });
  const r = await run(t, ['args', 'x']);
  assert.equal(r.code, REFUSED);
  assert.equal(r.out, '');
  assert.match(r.err, new RegExp(hostTemplate().name));
  assert.match(r.err, /is not installed/);
  assert.doesNotMatch(r.err, /npm install|https?:/);
  assert.ok(r.err.includes(launcherPkg.name));
  assert.equal(t.ran(), '', 'nothing ran');
});

test('launcher: wrong platform package is refused and never run', { skip }, async () => {
  const t = make({ platform: 'wrong' });
  const r = await run(t, ['args', 'x']);
  assert.equal(r.code, REFUSED);
  assert.equal(r.out, '');
  assert.match(r.err, /not built for this system/);
  assert.equal(t.ran(), '', 'nothing ran');
});

test('launcher: version mismatch is refused and the command is never run', { skip }, async () => {
  const t = make({ binVersion: '9.9.9' });
  const r = await run(t, ['args', 'x']);
  assert.equal(r.code, REFUSED);
  assert.equal(r.out, '');
  assert.match(r.err, /9\.9\.9/);
  assert.match(r.err, new RegExp(launcherPkg.version.replace(/\./g, '\\.')));
  assert.equal(t.ran(), '', 'nothing ran');
});

test('launcher: exit code of the binary is passed through', { skip }, async () => {
  const t = make();
  for (const n of [0, 1, 3, 7, 42, 70, 200]) {
    const r = await run(t, ['exit', String(n)]);
    assert.equal(r.code, n, `exit ${n}`);
  }
});

for (const [name, num] of [['SIGINT', 2], ['SIGTERM', 15]]) {
  test(`launcher: ${name} during a running command exits 128 plus the signal number`, { skip }, async () => {
    const t = make();
    const r = await run(t, ['wait'], {
      onLine: (out, child) => {
        if (out.includes('ready') && !child.sent) {
          child.sent = true;
          child.kill(name);
        }
      },
    });
    assert.equal(r.signal, null, 'the launcher itself exits, it is not killed');
    assert.equal(r.code, 128 + num);
  });
}

test('launcher: the binary is found only in the launcher own package tree', { skip }, async () => {
  const t = make({ platform: 'missing' });
  const name = hostTemplate().name;
  // Decoys: a parent node_modules, the current directory, and a node_modules in the current directory.
  const decoyMarker = path.join(t.tmp, 'decoy-ran.txt');
  installBinary(path.join(t.tmp, 'node_modules', name), 'ok', launcherPkg.version, decoyMarker);
  const cwd = path.join(t.tmp, 'work');
  installBinary(path.join(cwd, 'node_modules', name), 'ok', launcherPkg.version, decoyMarker);
  fs.copyFileSync(path.join(cwd, 'node_modules', name, 'bin', 'crosslens'), path.join(cwd, 'crosslens'));
  const r = await run(t, ['args', 'x'], { cwd });
  assert.equal(r.code, REFUSED);
  assert.equal(r.out, '');
  assert.match(r.err, /is not installed/);
  assert.equal(fs.existsSync(decoyMarker), false, 'no decoy ran');
  // With the real package in place, that one is used and the decoy is still not.
  installBinary(path.join(t.pkgDir, 'node_modules', name), 'ok', launcherPkg.version, t.marker);
  writeIntegrity(t);
  const ok = await run(t, ['args', 'real'], { cwd });
  assert.equal(ok.code, 0);
  assert.equal(ok.out, 'real\n');
  assert.equal(fs.existsSync(decoyMarker), false, 'no decoy ran');
});

test('launcher: a version probe that fails, is killed, prints more than the version line or prints nothing is refused', { skip }, async () => {
  const cases = {
    fail: /exit status 1/,
    signal: /signal SIGKILL/,
    extra: /exit status 0/,
    silent: /printed ""/,
  };
  for (const [probe, why] of Object.entries(cases)) {
    const t = make({ probe });
    const r = await run(t, ['args', 'x']);
    assert.equal(r.code, REFUSED, probe);
    assert.equal(r.out, '', probe);
    assert.match(r.err, /version check/, probe);
    assert.match(r.err, why, probe);
    assert.equal(t.ran(), '', `${probe}: nothing ran`);
  }
});

test('launcher: a symlink to a package or binary outside the launcher tree is refused', { skip }, async () => {
  const name = hostTemplate().name;
  // The platform package directory is a link to a good package outside the launcher.
  const a = make({ platform: 'missing' });
  installBinary(path.join(a.tmp, 'outside', name), 'ok', launcherPkg.version, a.marker);
  fs.mkdirSync(path.dirname(path.join(a.pkgDir, 'node_modules', name)), { recursive: true });
  fs.symlinkSync(path.join(a.tmp, 'outside', name), path.join(a.pkgDir, 'node_modules', name));
  const ra = await run(a, ['args', 'x']);
  assert.equal(ra.code, REFUSED);
  assert.match(ra.err, /outside/);
  assert.equal(a.ran(), '', 'nothing ran');
  // The binary inside the package is a link to a binary outside it.
  const b = make();
  const real = path.join(b.tmp, 'elsewhere');
  fs.renameSync(path.join(b.platformDir, 'bin', 'crosslens'), real);
  fs.symlinkSync(real, path.join(b.platformDir, 'bin', 'crosslens'));
  const rb = await run(b, ['args', 'x']);
  assert.equal(rb.code, REFUSED);
  assert.match(rb.err, /outside/);
  assert.equal(b.ran(), '', 'nothing ran');
});

test('launcher: changed bytes are refused before the version probe', { skip }, async () => {
  const t = make();
  const file = path.join(t.platformDir, 'bin', 'crosslens');
  fs.appendFileSync(file, '\n# Fixture content changed after packaging.\n');
  const result = await run(t, ['args', 'unchanged']);
  assert.equal(result.code, REFUSED);
  assert.match(result.err, /integrity/);
  assert.equal(t.ran(), '');
});
