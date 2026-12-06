#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { spawn } from 'node:child_process';

if (process.env.HEAVY_SLOT !== 'remote') throw new Error('refusing: pod-slot fallback');
const binary = process.env.UAT1142_REAL_BINARY;
if (!binary || !path.isAbsolute(binary)) throw new Error('absolute real gateway binary required');
const args = process.argv.slice(2);
const isGateway = args[0] === 'gateway';
const logDir = process.env.UAT1142_GATEWAY_LOGS;
if (isGateway && !logDir) throw new Error('per-gateway Debug log directory required');
const fd = isGateway ? fs.openSync(path.join(logDir, `gateway-${process.pid}.log`), 'wx', 0o600) : undefined;
if (fd !== undefined) fs.writeSync(fd,
  `wrapper=${process.pid} phase=${process.env.UAT1142_PHASE ?? 'bootstrap'} level=debug OMNIPUS_LOG_FILE=empty home=${process.env.OMNIPUS_HOME}\n`);
// File-only product logging disables console output. Preserve stdout/stderr so
// startGateway still observes its real "listening" startup readiness signal.
const child = spawn(binary, args, {
  env: { ...process.env, OMNIPUS_LOG_LEVEL: 'debug', OMNIPUS_LOG_FILE: '' },
  stdio: isGateway ? ['ignore', 'pipe', 'pipe'] : 'inherit',
});
let instrumentFailure;
const failInstrument = (error) => {
  instrumentFailure ??= error;
  process.stderr.write(`BLOCKED: gateway log instrument failed: ${error.message}\n`);
  if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
};
if (isGateway) {
  const mirror = (destination) => (chunk) => {
    try {
      fs.writeSync(fd, chunk);
      destination.write(chunk);
    } catch (error) {
      failInstrument(error);
    }
  };
  child.stdout.on('data', mirror(process.stdout));
  child.stderr.on('data', mirror(process.stderr));
  process.stdout.on('error', failInstrument);
  process.stderr.on('error', (error) => {
    instrumentFailure ??= error;
    if (child.exitCode === null && child.signalCode === null) child.kill('SIGTERM');
  });
}
for (const signal of ['SIGTERM', 'SIGINT']) {
  process.on(signal, () => {
    if (child.exitCode === null && child.signalCode === null) child.kill(signal);
  });
}
let spawnFailure;
child.on('error', (error) => {
  spawnFailure = error;
  process.stderr.write(`BLOCKED: real gateway child could not start: ${error.message}\n`);
});
const [code, signal] = await new Promise((resolve) => child.once('close', (...result) => resolve(result)));
// close, rather than exit, means both pipes drained into the preserved log.
if (fd !== undefined) {
  try {
    fs.writeSync(fd, `\nwrapper child close: code=${code} signal=${signal ?? 'none'} instrumentFailure=${Boolean(instrumentFailure)} spawnFailure=${Boolean(spawnFailure)}\n`);
    fs.closeSync(fd);
  } catch (error) {
    instrumentFailure ??= error;
    process.stderr.write(`BLOCKED: gateway log finalization failed: ${error.message}\n`);
  }
}
process.exitCode = instrumentFailure || spawnFailure ? 1 : (code ?? (128 + (os.constants.signals[signal] ?? 0)));
