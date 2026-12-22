#!/usr/bin/env node
'use strict';
// Finds the crosslens binary for this system and runs it. It reads, writes and downloads nothing
// else. The binary is looked for only in node_modules inside this package, never in the current
// directory or in a parent node_modules.
//
// Exit codes. When the launcher itself refuses to run, it exits with 70. spec.md 7.2 gives the
// binary the codes 0 to 9, and a binary ended by a signal gives 128 plus the signal number, so 70
// tells the caller that the binary was never started. Otherwise the launcher exits with the
// binary's own code, or 128 plus the signal number.
const fs = require('node:fs');
const { createHash } = require('node:crypto');
const os = require('node:os');
const path = require('node:path');
const { spawn, spawnSync } = require('node:child_process');

const pkgDir = __dirname;
const own = JSON.parse(fs.readFileSync(path.join(pkgDir, 'package.json'), 'utf8'));
const REFUSED = 70;
const target = `${process.platform}-${process.arch}`;
const name = `${own.name}-${target}`;

function refuse(...lines) {
  process.stderr.write(`crosslens: ${lines.join('\n')}\n`);
  process.exit(REFUSED);
}

if (!(name in own.optionalDependencies)) {
  refuse(`no binary is built for ${process.platform} on ${process.arch}.`);
}
const dir = path.join(pkgDir, 'node_modules', name);
let meta;
try {
  meta = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
} catch {
  meta = null;
}
const bin = path.join(dir, 'bin', process.platform === 'win32' ? 'crosslens.exe' : 'crosslens');
if (meta === null || !fs.existsSync(bin)) {
  refuse(
    `the package ${name} is not installed, so there is no binary for this system.`,
    'It is an optional dependency, and the package manager or an omit option may have skipped it.',
    `Check the approved distribution instructions for ${own.name}@${own.version} with optional dependencies enabled.`,
  );
}
if (meta.name !== name || meta.version !== own.version || !Array.isArray(meta.os) ||
    !meta.os.includes(process.platform) || !Array.isArray(meta.cpu) || !meta.cpu.includes(process.arch)) {
  refuse(`the package found at ${dir} is not built for this system (${process.platform} on ${process.arch}). Nothing was run.`);
}
// Real paths, so a link cannot lead out of this package's own node_modules.
const realDir = fs.realpathSync(dir);
const realBin = fs.realpathSync(bin);
if (!realDir.startsWith(path.join(fs.realpathSync(pkgDir), 'node_modules') + path.sep) || !realBin.startsWith(realDir + path.sep)) {
  refuse(`${name} points outside the crosslens package. Nothing was run.`);
}

// The launcher package holds digests copied from the verified release provenance at pack time.
// A platform package cannot supply its own trust input, even for the first version probe.
let valid = false;
try {
  const integrity = JSON.parse(fs.readFileSync(path.join(pkgDir, 'integrity.json'), 'utf8'));
  const expected = integrity.targets[target];
  const binary = fs.statSync(realBin);
  valid = integrity.version === own.version && typeof expected === 'string' && /^[0-9a-f]{64}$/.test(expected) &&
    binary.isFile() && binary.size > 0 && binary.size <= 128 * 1024 * 1024 &&
    createHash('sha256').update(fs.readFileSync(realBin)).digest('hex') === expected;
} catch {
  // A missing or unreadable trust manifest is a refusal.
}
if (!valid) refuse(`the ${target} binary failed integrity verification. Nothing was run.`);

const probe = spawnSync(realBin, ['version'], { encoding: 'utf8', timeout: 10000 });
if (probe.status !== 0 || probe.stdout !== `crosslens ${own.version}\n`) {
  const ended = probe.signal ? `ended by signal ${probe.signal}` : probe.error ? probe.error.message : `exit status ${probe.status}`;
  refuse(
    `the binary failed the version check (${ended}, printed "${(probe.stdout ?? '').trim()}").`,
    `It must exit 0 and print exactly "crosslens ${own.version}", the version of this launcher. Nothing was run.`,
  );
}

const child = spawn(realBin, process.argv.slice(2), { stdio: 'inherit' });
child.on('error', (e) => refuse(`could not start ${realBin}: ${e.message}`));
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => child.kill(sig));
child.on('exit', (code, signal) => process.exit(signal ? 128 + os.constants.signals[signal] : code));
