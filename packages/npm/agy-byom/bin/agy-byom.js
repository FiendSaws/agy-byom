#!/usr/bin/env node
'use strict';
const os = require('node:os');
const path = require('node:path');
const fs = require('node:fs');
const { spawnSync } = require('node:child_process');
const { defaultBinDir, binaryName } = require('../lib/platform');
const { installBinary, runSetup } = require('../lib/install');
const pkg = require('../package.json');

const { env } = process;

const HELP = `agy-byom installer (npm)

  npx -y agy-byom@latest install [--binary-only]   Download, verify and install agy-byom, then set up the service,
                                                    Antigravity integration and the BYOM Studio plugin
  agy-byom <command> ...                           Any other command runs the installed agy-byom binary

  --binary-only   Only download and verify the binary; skip the service, integration and plugin setup

Environment:
  AGY_BYOM_VERSION=vX.Y.Z   Install a specific release (default: the release matching this package)
  AGY_BYOM_BIN_DIR=<dir>    Install directory (default: ~/.local/bin, %LOCALAPPDATA%\\agy-byom\\bin on Windows)
  AGY_BYOM_SKIP_CHECKSUM=1  Skip SHA-256 verification (not recommended)
`;

function run(bin, args) {
  const r = spawnSync(bin, args, { stdio: 'inherit' });
  if (r.error) {
    console.error(`Could not run ${bin}: ${r.error.message}`);
    return 1;
  }
  return r.status === null ? 1 : r.status;
}

async function main(argv) {
  const [cmd, ...rest] = argv;
  const platform = process.platform;
  const binDir = defaultBinDir(platform, env, os.homedir());
  const installed = path.join(binDir, binaryName(platform));

  if (!cmd || cmd === '-h' || cmd === '--help') {
    process.stdout.write(HELP);
    return 0;
  }
  if (cmd === 'install') {
    const unknown = rest.filter((a) => a !== '--binary-only');
    if (unknown.length) {
      console.error(`Unknown option: ${unknown[0]}\n\n${HELP}`);
      return 2;
    }
    const bin = await installBinary({ platform, arch: process.arch, env, binDir, version: pkg.version, log: console.log });
    if (rest.includes('--binary-only')) return 0;
    const status = runSetup(bin, run, console.log);
    if (status === 0) {
      console.log('\nReady! Open Antigravity, then run `agy-byom verify` to check that your models show up.');
      if (!(env.PATH || '').split(path.delimiter).includes(binDir)) {
        console.log(`Add ${binDir} to PATH to run \`agy-byom\` from a terminal.`);
      }
    }
    return status;
  }
  if (!fs.existsSync(installed)) {
    console.error(`agy-byom is not installed yet (looked for ${installed}).\nRun: npx -y agy-byom@latest install`);
    return 1;
  }
  return run(installed, argv);
}

main(process.argv.slice(2)).then(
  (code) => process.exit(code),
  (err) => {
    console.error(`Error: ${err.message}`);
    process.exit(1);
  },
);
