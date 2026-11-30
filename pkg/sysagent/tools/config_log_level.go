// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// gatewayLogLevelConfigKey is the dotted key of the saved log level.
const gatewayLogLevelConfigKey = "gateway.log_level"

// errLogLevelSetByEnv is set_config's refusal while OMNIPUS_LOG_LEVEL is set
// (Settings redesign #1519, S-01; CA ruling 2026-11-29, option A). Its text
// is config.LogLevelEnvRefusal, the one sentence the screen, the API and an
// agent all read; it is a full sentence for people, so it is carried by a
// type instead of errors.New (Go error-string style, ST1005).
var errLogLevelSetByEnv error = logLevelSetByEnvError{}

type logLevelSetByEnvError struct{}

func (logLevelSetByEnvError) Error() string { return config.LogLevelEnvRefusal }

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

// checkLogLevelSectionValue refuses, before any other key check, a "gateway"
// section write (any key spelling) whose object value changes log_level while
// OMNIPUS_LOG_LEVEL is set. Such a write is refused anyway (the whole
// section is not writable through this tool), but the refusal must name the
// variable, so the caller learns why the level cannot change (S-01). current
// is cfg.Gateway.LogLevel.
func checkLogLevelSectionValue(key string, value any, current string) error {
	if !config.LogLevelEnvLocked() || !strings.EqualFold(key, "gateway") {
		return nil
	}
	section, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	for field, level := range section {
		if !strings.EqualFold(field, "log_level") {
			continue
		}
		if text, isText := level.(string); !isText || text != current {
			return errLogLevelSetByEnv
		}
	}
	return nil
}
