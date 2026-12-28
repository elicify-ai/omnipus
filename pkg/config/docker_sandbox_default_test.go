// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The runtime names are declared by OmnipusSandboxConfig.Mode and the gateway command.
const (
	imageSandboxEnv  = "OMNIPUS_SANDBOX_MODE"
	imageSandboxFlag = "--sandbox"
)

var (
	imageEnvWords          = regexp.MustCompile(`(?:[^\s'"\\]|\\.|"(?:[^"\\]|\\.)*"|'[^']*')+`)
	imageShellTokens       = regexp.MustCompile(`(?:^|[\s;&|])#.*|"(?:[^"\\]|\\.)*"|'[^']*'|\\.`)
	imageModeEnvAssignment = regexp.MustCompile(`(?:^|[\s;"'(&|,])` + imageSandboxEnv + `\s*=`)
	imageModeExport        = regexp.MustCompile(`(?:^|[\s;"'(&|])export\s+(?:[^;\n&|]+\s+)?["']?` +
		imageSandboxEnv + `(?:$|[\s;="'&|])`)
	imageModeFlag = regexp.MustCompile(`(?:^|[\s,;"'(&|])` + imageSandboxFlag + `(?:$|[\s,;="'&|])`)
)

// TestDockerImagesLeaveSandboxModeUnset guards packaging, not kernel availability.
// Setting even Enforce in the recipe would override the user's saved choice.
func TestDockerImagesLeaveSandboxModeUnset(t *testing.T) {
	for _, name := range []string{"Dockerfile.heavy", "Dockerfile.goreleaser"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("..", "..", "docker", name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read image recipe %s: %v", path, err)
			}
			if strings.TrimSpace(string(data)) == "" {
				t.Fatalf("empty image recipe %s", path)
			}
			startup, modeLine := dockerImageSandboxSettings(string(data))
			if modeLine != 0 {
				t.Errorf("%s:%d: image must leave sandbox mode unset", path, modeLine)
			}
			if !startup {
				t.Errorf("%s: image recipe must declare ENTRYPOINT or CMD in the final stage", path)
			}
		})
	}
}

func TestDockerImageSandboxGuardRecognizesModeSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		recipe   string
		modeLine int
	}{
		{"env-equals", "ENV " + imageSandboxEnv + "=enforce", 2},
		{"env-space", "env\t" + imageSandboxEnv + " permissive", 2},
		{"env-multiple", `ENV LABEL="with spaces" ` + imageSandboxEnv + `="off"`, 2},
		{"env-continuation", "ENV LABEL=ok \\\n  # intervening comment\n  " + imageSandboxEnv + "=off", 2},
		{"env-arg", "ARG MODE=permissive\nENV " + imageSandboxEnv + "=${MODE}", 3},
		{"entrypoint-json", `ENTRYPOINT ["omnipus", "start", "` + imageSandboxFlag + `=off"]`, 2},
		{"cmd-json", `CMD ["start", "` + imageSandboxFlag + `", "permissive"]`, 2},
		{"cmd-shell", "CMD omnipus start " + imageSandboxFlag + " off", 2},
		{"export-shell", "ENTRYPOINT export " + imageSandboxEnv + "=off; exec omnipus start", 2},
		{"export-shell-json", `ENTRYPOINT ["sh", "-c", "export ` + imageSandboxEnv + `=off; exec omnipus start"]`, 2},
		{"inline-shell-env", "CMD " + imageSandboxEnv + "=off omnipus start", 2},
		{"dockerfile-comments", "  # ENV " + imageSandboxEnv + "=off\n" +
			"# ENTRYPOINT omnipus " + imageSandboxFlag + " off", 0},
		{"shell-comment", "CMD omnipus start # export " + imageSandboxEnv + "=off", 0},
		{"env-lookalike", "ENV " + imageSandboxEnv + "_LABEL=off", 0},
		{"env-value", "ENV LABEL='text " + imageSandboxEnv + "=off'", 0},
		{"flag-lookalike", "CMD omnipus start " + imageSandboxFlag + "-label=off", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			startup, line := dockerImageSandboxSettings("FROM scratch\n" + tc.recipe + "\nCMD [\"start\"]\n")
			if !startup || line != tc.modeLine {
				t.Fatalf("got startup=%t, mode line=%d; want startup=true, mode line=%d", startup, line, tc.modeLine)
			}
		})
	}
}

// Inspect literal settings in logical instructions without evaluating the Dockerfile.
// A build argument alone sets no runtime mode; the ENV or command using it does.
func dockerImageSandboxSettings(recipe string) (startup bool, modeLine int) {
	var logical strings.Builder
	var start int
	for i, raw := range strings.Split(recipe, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if logical.Len() == 0 {
			start = i + 1
		}
		if prefix, more := strings.CutSuffix(line, `\`); more {
			logical.WriteString(prefix)
			continue
		}
		logical.WriteString(line)
		instruction := strings.TrimSpace(logical.String())
		logical.Reset()
		separator := strings.IndexAny(instruction, " \t")
		if separator == -1 {
			continue
		}
		verb, args := strings.ToUpper(instruction[:separator]), strings.TrimSpace(instruction[separator:])
		switch verb {
		case "FROM":
			startup = false
		case "ENV":
			if imageEnvSetsMode(args) && modeLine == 0 {
				modeLine = start
			}
		case "ENTRYPOINT", "CMD", "RUN":
			command, setsMode := imageCommandSettings(args, verb != "RUN")
			startup = startup || verb != "RUN" && command
			if setsMode && modeLine == 0 {
				modeLine = start
			}
		}
	}
	return startup, modeLine
}

func imageCommandSettings(command string, checkFlag bool) (hasCommand, setsMode bool) {
	var argv []string
	if strings.HasPrefix(command, "[") && json.Unmarshal([]byte(command), &argv) == nil {
		if len(argv) == 0 || argv[0] == "" {
			return false, false
		}
		for i, arg := range argv {
			if strings.HasPrefix(arg, imageSandboxEnv+"=") ||
				(checkFlag && (arg == imageSandboxFlag || strings.HasPrefix(arg, imageSandboxFlag+"="))) {
				return true, true
			}
			if i > 0 && argv[i-1] == "-c" && imageShellSetsMode(arg, checkFlag) {
				return true, true
			}
		}
		return true, false
	}
	return command != "", imageShellSetsMode(command, checkFlag)
}

func imageShellSetsMode(command string, checkFlag bool) bool {
	// A shell comment begins at an unquoted word boundary. Quoted and escaped
	// text is consumed as a unit so that a literal '#' does not hide a setting.
	command = imageShellTokens.ReplaceAllStringFunc(command, func(token string) string {
		if strings.HasPrefix(strings.TrimLeft(token, " \t\r\n;&|"), "#") {
			return " "
		}
		return token
	})
	return imageModeEnvAssignment.MatchString(command) || imageModeExport.MatchString(command) ||
		checkFlag && imageModeFlag.MatchString(command)
}

func imageEnvSetsMode(args string) bool {
	words := imageEnvWords.FindAllString(args, -1)
	if len(words) == 0 {
		return false
	}
	if !strings.Contains(words[0], "=") {
		// Legacy key value form: everything after the first word is the value.
		return strings.Trim(words[0], `"'`) == imageSandboxEnv
	}
	for _, word := range words {
		if key, _, ok := strings.Cut(word, "="); ok && strings.Trim(key, `"'`) == imageSandboxEnv {
			return true
		}
	}
	return false
}
