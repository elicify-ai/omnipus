//go:build race

package gateway

// pgRaceDetectorOn is true only in a -race build. TestProgramCredential_WriterReferences
// reads and type-checks source files one after another: it starts no server and no
// goroutine of ours, so the race detector can find nothing there and only makes it
// slow (about 300 s). The same test runs, with every platform and file, in the
// normal (non-race) job. CA decision 2026-12-25 (train-f).
const pgRaceDetectorOn = true
