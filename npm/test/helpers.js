'use strict';
// Shared by the launcher tests. Everything is built in a temporary directory and nothing leaves
// the machine: the "binary" is a shell script that the test writes itself.
const fs = require('node:fs');
const { createHash } = require('node:crypto');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

const made = [];
process.on('exit', () => made.forEach((d) => fs.rmSync(d, { recursive: true, force: true })));

const npmDir = path.resolve(__dirname, '..');
const launcherDir = path.join(npmDir, 'crosslens');
const platformsDir = path.join(npmDir, 'platforms');
const launcherPkg = JSON.parse(fs.readFileSync(path.join(launcherDir, 'package.json'), 'utf8'));

function readJSON(p) {
  return JSON.parse(fs.readFileSync(p, 'utf8'));
}

// The template for the system running the test: the launcher must agree with it.
function hostTemplate() {
  for (const d of fs.readdirSync(platformsDir)) {
    const pkg = readJSON(path.join(platformsDir, d, 'package.json'));
    if (pkg.os.includes(process.platform) && pkg.cpu.includes(process.arch)) return pkg;
  }
  return null;
}

// A fake binary. `version` prints the given version. Any other call is recorded in the marker
// file, then: `args` prints its arguments one per line, `cat` copies standard input, `exit N`
// exits with N, `wait` says it is ready and then sleeps until a signal ends it.
// `probe` bends the `version` answer: 'fail' exits 1 after printing it, 'extra' prints a second line,
// 'silent' prints nothing, 'signal' prints it and then kills itself.
function fakeBinary(version, marker, probe) {
  const line = `echo "crosslens ${version}"`;
  const answer = {
    fail: `${line}; exit 1`,
    extra: `${line}; echo more; exit 0`,
    silent: 'exit 0',
    signal: `${line}; kill -KILL $$`,
  }[probe] ?? `${line}; exit 0`;
  return `#!/bin/sh
if [ "$1" = version ]; then ${answer}; fi
echo "$@" >> '${marker}'
cmd="$1"; shift
case "$cmd" in
  args) printf '%s\\n' "$@";;
  cat) cat;;
  exit) exit "$1";;
  wait) echo ready; exec sleep 30;;
esac
`;
}

// make builds <tmp>/node_modules/crosslens (the launcher) and, depending on `platform`, the
// platform package inside the launcher's own node_modules: 'ok', 'missing' or 'wrong'.
function make({ platform = 'ok', binVersion = launcherPkg.version, probe } = {}) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'crosslens-npm-'));
  made.push(tmp);
  const pkgDir = path.join(tmp, 'node_modules', 'crosslens');
  fs.mkdirSync(pkgDir, { recursive: true });
  fs.copyFileSync(path.join(launcherDir, 'package.json'), path.join(pkgDir, 'package.json'));
  fs.copyFileSync(path.join(launcherDir, 'crosslens.js'), path.join(pkgDir, 'crosslens.js'));
  const marker = path.join(tmp, 'ran.txt');
  const host = hostTemplate();
  const t = {
    tmp,
    marker,
    launcher: path.join(pkgDir, 'crosslens.js'),
    pkgDir,
    host,
    ran: () => (fs.existsSync(marker) ? fs.readFileSync(marker, 'utf8') : ''),
  };
  if (platform !== 'missing') {
    t.platformDir = path.join(pkgDir, 'node_modules', host.name);
    installBinary(t.platformDir, platform, binVersion, marker, probe);
    writeIntegrity(t);
  }
  return t;
}

function writeIntegrity(t) {
  const host = hostTemplate();
  const target = `${process.platform}-${process.arch}`;
  const binary = path.join(t.pkgDir, 'node_modules', host.name, 'bin', 'crosslens');
  const hash = createHash('sha256').update(fs.readFileSync(binary)).digest('hex');
  fs.writeFileSync(path.join(t.pkgDir, 'integrity.json'), JSON.stringify({ version: launcherPkg.version, targets: { [target]: hash } }));
}

function installBinary(dir, kind, version, marker, probe) {
  fs.mkdirSync(path.join(dir, 'bin'), { recursive: true });
  const host = hostTemplate();
  const meta = { name: host.name, version: launcherPkg.version, os: host.os, cpu: host.cpu };
  if (kind === 'wrong') {
    meta.os = [host.os[0] === 'linux' ? 'darwin' : 'linux'];
    meta.cpu = [host.cpu[0] === 'arm64' ? 'x64' : 'arm64'];
  }
  fs.writeFileSync(path.join(dir, 'package.json'), JSON.stringify(meta));
  const bin = path.join(dir, 'bin', 'crosslens');
  fs.writeFileSync(bin, fakeBinary(version, marker, probe), { mode: 0o755 });
}

// run starts the launcher and collects what it does. `onLine` can react to standard output.
function run(t, args, { stdin = '', cwd = t.tmp, onLine } = {}) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [t.launcher, ...args], { cwd, stdio: ['pipe', 'pipe', 'pipe'] });
    let out = '';
    let err = '';
    child.stdout.on('data', (b) => {
      out += b;
      if (onLine) onLine(out, child);
    });
    child.stderr.on('data', (b) => (err += b));
    child.stdin.end(stdin);
    child.on('close', (code, signal) => resolve({ code, signal, out, err }));
  });
}

module.exports = { make, run, readJSON, installBinary, writeIntegrity, hostTemplate, launcherPkg, launcherDir, platformsDir };
