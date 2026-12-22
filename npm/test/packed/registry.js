'use strict';
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { launcherPkg } = require(path.resolve(__dirname, '..', 'helpers'));
const { name: launcher, version, optionalDependencies } = launcherPkg;

function tarName(name) {
  return `${name.slice(1).replace('/', '-')}-${version}.tgz`;
}

// Use the metadata the customer will actually install. Only the six named
// files are ever read and client strings do not become filesystem paths.
function index(dir) {
  const packages = new Map();
  for (const name of [launcher, ...Object.keys(optionalDependencies)]) {
    const file = path.join(dir, tarName(name));
    const pkg = JSON.parse(execFileSync('tar', ['-xOf', file, 'package/package.json']));
    if (pkg.name !== name || pkg.version !== version) throw new Error('packed identity mismatch');
    packages.set(name, pkg);
  }
  return packages;
}

function start(dir) {
  const packages = index(dir);
  const server = http.createServer((req, res) => {
    let url;
    try { url = decodeURIComponent(req.url); } catch { return res.writeHead(400).end(); }
    for (const [name, pkg] of packages) {
      const file = tarName(name);
      const route = `/${name}/-/${file}`;
      if (url === route) return fs.createReadStream(path.join(dir, file)).on('error', () => res.destroy()).pipe(res);
      if (url !== '/' + name) continue;
      const tarball = `http://127.0.0.1:${server.address().port}${route}`;
      res.setHeader('content-type', 'application/json');
      return res.end(JSON.stringify({
        name, 'dist-tags': { latest: version },
        versions: { [version]: { ...pkg, dist: { tarball } } },
      }));
    }
    res.writeHead(404).end();
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve(server));
  });
}

module.exports = { start, index, launcher, version, tarName };
