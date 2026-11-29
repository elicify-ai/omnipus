// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"errors"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// gatewayLogLevelConfigKey is the dotted key of the saved log level.
const gatewayLogLevelConfigKey = "gateway.log_level"

// errLogLevelSetByEnv is set_config's refusal while OMNIPUS_LOG_LEVEL is set
// (Settings redesign #1519, S-01; CA ruling 2026-11-29, option A).
var errLogLevelSetByEnv = errors.New(config.LogLevelEnvRefusal)

// checkLogLevelWritable refuses a set_config write that names
// gateway.log_level, or that changed the log level through a section write
// ("gateway" with an object value), while OMNIPUS_LOG_LEVEL is set: the
// variable outranks the saved value, so the write would be saved and never
// take effect. before is cfg.Gateway.LogLevel read before the mutation;
// returning an error rolls the mutation back (WithConfig), so nothing is
// written.
func checkLogLevelWritable(key, before string, cfg *config.Config) error {
	if !config.LogLevelEnvLocked() {
		return nil
	}
	if strings.EqualFold(key, gatewayLogLevelConfigKey) || cfg.Gateway.LogLevel != before {
		return errLogLevelSetByEnv
	}
	return nil
}
