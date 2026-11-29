// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import "os"

// EnvLogLevel is the environment variable that outranks the saved
// gateway.log_level (the env tag on GatewayConfig.LogLevel). The two
// spellings must stay the same.
const EnvLogLevel = "OMNIPUS_LOG_LEVEL"

// LogLevelEnvRefusal is the refusal every writer of gateway.log_level
// (PUT /api/v1/config, the set_config tool) answers while LogLevelEnvLocked
// is true. One text, so the screen, the API and an agent read the same.
const LogLevelEnvRefusal = "The log level is set by the " + EnvLogLevel +
	" environment variable, which outranks the saved setting, so nothing was saved. " +
	"To change the log level, change or remove " + EnvLogLevel + " and restart Omnipus."

// LogLevelEnvLocked reports whether OMNIPUS_LOG_LEVEL is set for this
// process and is therefore outranking any saved gateway.log_level
// (Settings redesign #1519, S-01; CA ruling 2026-11-29, option A).
//
// Exported for the gateway: GET /api/v1/config serves it as
// gateway.log_level_env_override so the UI locks the control, and every
// write that would change the saved log level is refused while it is true —
// a saved change would persist and change nothing at runtime.
//
// "Set" is os.LookupEnv's answer, empty value included: env.Parse (the
// loader) applies a present-but-empty OMNIPUS_LOG_LEVEL too (it has no
// envDefault), so an empty value still outranks the saved one.
func LogLevelEnvLocked() bool {
	_, ok := os.LookupEnv(EnvLogLevel)
	return ok
}
