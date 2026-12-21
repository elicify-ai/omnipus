// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build race && linux

package preview

// Race builds on Linux only. Windows and macOS keep 512 MiB with and without
// race: the reservation below exists only against the Linux data-size limit;
// a Windows test pins the job limit to 512 MiB.
//
// The race detector reserves about 512 MiB of data space for itself; the
// helper program is the race-built test binary and needs about 520.3 MiB
// (measured peak VmData, 30 runs,
// reviews-teamc-2176/measure-helper-vmdata-race-4096-run30-2026-12-21.log.txt).
// 768 MiB leaves about 247 MiB. Every other build keeps 512 MiB
// (programs_limit_norace.go).
const programMemory = 768 << 20
