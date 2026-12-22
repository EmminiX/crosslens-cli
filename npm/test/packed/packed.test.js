'use strict';
const assert = require('node:assert/strict');
const cp = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { start, version, launcher, tarName } = require('./registry');

const packed = process.argv[2], bindir = process.argv[3];
if (!packed || !bindir || !fs.existsSync(packed) || !fs.existsSync(bindir)) process.exit(2);
const host = `${launcher}-${process.platform}-${process.arch}`;
const binary = process.platform === 'win32' ? 'crosslens.exe' : 'crosslens';
function command(file, args, options = {}) { return cp.spawnSync(file, args, { encoding: 'utf8', timeout: 30000, ...options }); }
function run(file, args, options = {}) { return new Promise((resolve, reject) => { const child = cp.spawn(file, args, { ...options, stdio: ['ignore', 'pipe', 'pipe'] }); let out = '', err = ''; child.stdout.on('data', b => out += b); child.stderr.on('data', b => err += b); child.on('error', reject); child.on('close', status => resolve({ status, stdout: out, stderr: err })); }); }
function untar(file, into) { fs.mkdirSync(into, { recursive: true }); assert.equal(command('tar', ['-xzf', file, '-C', into]).status, 0); return path.join(into, 'package'); }
async function installed(omit) {
  const prefix = fs.mkdtempSync(path.join(os.tmpdir(), 'crosslens-packed-'));
  let server;
  try {
    server = await start(packed);
    const registry = `http://127.0.0.1:${server.address().port}/`;
    // npm 10 still installs optional packages with -g --omit=optional.
    // A project install exercises the real omission, without deleting files.
    const args = ['install', omit ? '--omit=optional' : '-g', '--prefix', prefix, '--cache', path.join(prefix, 'cache'),
      '--registry', registry, '--no-audit', '--no-fund', '--ignore-scripts', '--fetch-retries=0',
      '--userconfig', path.join(prefix, 'user'), '--globalconfig', path.join(prefix, 'global')];
    args.push(`${launcher}@${version}`);
    const result = await run('npm', args, { cwd: prefix, env: { HOME: prefix, PATH: process.env.PATH } });
    assert.equal(result.status, 0, result.stderr);
    const modules = omit ? path.join(prefix, 'node_modules') :
      path.join(prefix, 'lib', 'node_modules', launcher, 'node_modules');
    const executable = omit ? path.join(modules, '.bin') : path.join(prefix, 'bin');
    return { prefix, server, launcher: path.join(executable, 'crosslens'),
      pkg: path.join(modules, host), file: path.join(modules, host, 'bin', binary) };
  } catch (error) {
    server?.close();
    fs.rmSync(prefix, { recursive: true, force: true });
    throw error;
  }
}
function clean(t) { t.server.close(); fs.rmSync(t.prefix, { recursive: true, force: true }); }
function notices() {
  const root = path.resolve(__dirname, '..', '..', '..');
  const { commit } = JSON.parse(fs.readFileSync(path.join(bindir, 'build.json')));
  const legal = ['LICENSE', 'NOTICE', 'THIRD_PARTY.md', 'THIRD_PARTY_NOTICES'];
  const tree = command('git', ['ls-tree', '-r', '--name-only', '-z', commit, '--', 'third_party'], { cwd: root });
  assert.equal(tree.status, 0, tree.stderr);
  const required = [...legal, ...tree.stdout.split('\0').filter(Boolean)];
  assert.ok(required.includes('third_party/cloudflare/security-audit-skill/LICENSE'));
  const contents = required.map(file => {
    const original = command('git', ['show', `${commit}:${file}`], { cwd: root, encoding: null });
    assert.equal(original.status, 0, `cannot read ${file} at ${commit}`);
    return [file, original.stdout];
  });
  const launcher = JSON.parse(fs.readFileSync(path.join(root, 'npm', 'crosslens', 'package.json')));
  for (const name of [launcher.name, ...Object.keys(launcher.optionalDependencies)]) {
    const tarball = path.join(packed, tarName(name));
    for (const [file, original] of contents) {
      const entry = command('tar', ['-xOf', tarball, 'package/' + file], { encoding: null });
      assert.equal(entry.status, 0, `${name} is missing ${file}`);
      assert.deepEqual(entry.stdout, original, `${name} changed ${file}`);
    }
  }
}
async function normal(t) {
  const r = command(t.launcher, ['version']);
  assert.equal(r.status, 0, r.stderr);
  assert.equal(r.stdout, `crosslens ${version}\n`);
}

async function omitted(t) {
  assert.equal(fs.existsSync(t.pkg), false);
  const r = command(t.launcher, ['version']);
  assert.equal(r.status, 70);
  assert.ok(r.stderr.includes(host));
  assert.doesNotMatch(r.stderr, /npm install|https?:/);
}

async function wrongPlatform(t) {
  const wrong = host.endsWith('linux-x64') ? launcher + '-darwin-x64' : launcher + '-linux-x64';
  fs.rmSync(t.pkg, { recursive: true });
  fs.renameSync(untar(path.join(packed, tarName(wrong)), path.join(t.prefix, 'wrong')), t.pkg);
  const r = command(t.launcher, ['version']);
  assert.equal(r.status, 70);
  assert.match(r.stderr, /not built for this system/);
}

async function mismatch(t) {
  const meta = path.join(t.pkg, 'package.json');
  const pkg = JSON.parse(fs.readFileSync(meta));
  fs.writeFileSync(meta, JSON.stringify({ ...pkg, version: '0.0.0' }));
  assert.equal(command(t.launcher, ['version']).status, 70);
}

async function tampered(t) {
  const marker = path.join(t.prefix, 'ran');
  fs.writeFileSync(t.file, '#!/bin/sh\necho ran > "$MARKER"\n');
  fs.chmodSync(t.file, 0o755);
  const r = command(t.launcher, ['version'], { env: { PATH: process.env.PATH, MARKER: marker } });
  assert.equal(r.status, 70);
  assert.match(r.stderr, /integrity/);
  assert.equal(fs.existsSync(marker), false, 'changed binary ran before the digest check');
}

async function exitCode(t) {
  const args = ['prepare', t.prefix, '--ref', 'HEAD', '--tier', 'T0'];
  for (const exe of [t.file, t.launcher]) assert.equal(command(exe, args).status, 3);
}

async function interrupt(t) {
  // A writer can open the pipe only once the CLI, after its probe, is reading.
  const pipe = path.join(t.prefix, 'envelope');
  assert.equal(command('mkfifo', [pipe]).status, 0);
  const child = cp.spawn(t.launcher, ['validate', pipe], { timeout: 15000 });
  const result = new Promise((resolve, reject) => {
    child.once('error', reject);
    child.once('close', resolve);
  });
  let fd;
  try {
    const end = Date.now() + 10000;
    while (fd === undefined && Date.now() < end) {
      try { fd = fs.openSync(pipe, fs.constants.O_WRONLY | fs.constants.O_NONBLOCK); }
      catch (error) {
        if (error.code !== 'ENXIO') throw error;
        await new Promise(resolve => setTimeout(resolve, 25));
      }
    }
    assert.notEqual(fd, undefined, 'binary never reached validate');
    child.kill('SIGINT');
    assert.equal(await result, 130);
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
    if (child.exitCode === null) child.kill();
  }
}

const cases = [
  ['licence and notice files in every tarball', notices],
  ['normal start', normal],
  ['omitted optional dependency', omitted],
  ['wrong platform package', wrongPlatform],
  ['version mismatch', mismatch],
  ['changed binary refused before invocation', tampered],
  ['exit code passed through', exitCode],
  ['interrupt during a running command', interrupt],
];
(async () => {
  let failed = 0;
  for (const [i, [description, test]] of cases.entries()) {
    let t;
    try {
      if (test !== notices) t = await installed(test === omitted);
      await test(t);
      console.log(`ok ${i + 1} - packed: ${description}`);
    } catch (error) {
      failed++;
      console.log(`not ok ${i + 1} - packed: ${description}\n# ${error.message}`);
    } finally { if (t) clean(t); }
  }
  console.log(`# pass ${cases.length - failed}\n# fail ${failed}\n# skipped 0`);
  process.exitCode = failed ? 1 : 0;
})();
