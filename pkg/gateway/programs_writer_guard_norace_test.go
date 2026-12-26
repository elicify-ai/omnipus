//go:build !race

package gateway

// pgRaceDetectorOn is false in a normal build: see programs_writer_guard_race_test.go.
const pgRaceDetectorOn = false
