package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// CheckStagedInstall runs the install checks of §7.2's install row on a staged
// folder without publishing it: the same capture, path rules (no
// dot-component), valid SKILL.md under the staged metadata rule, sizes and the
// §7.4 secret check that ApplyChange's install runs (captureStaged). The
// install review answers its refusal before it offers Install, so Install is
// never offered for a package it will refuse (Chief Architect ruling, 6 Dec
// 2026 08:58Z, call 2).
//
// A refusal is a *ChangeError with the code ApplyChange would answer and the
// same "the change to '<slug>' was not saved: <reason>" text; a failure to
// read the staged folder is a *ChangeError with ErrStorage. Nothing is
// published and no audit line is written: this is a check, not a change. The
// blobs the capture writes go to a temporary folder beside the staged folder,
// removed before returning.
func CheckStagedInstall(slug, stagedDir string) error {
	scratch, err := os.MkdirTemp(filepath.Dir(stagedDir), ".install-check-")
	if err != nil {
		return stagedCheckStorage(slug, err)
	}
	defer os.RemoveAll(scratch)
	res, err := captureTree(stagedDir, captureOptions{op: "stage", blobDir: scratch})
	if err != nil {
		var lim *captureLimitError
		var instr *instructionLimitError
		switch {
		case errors.As(err, &lim):
			return stagedCheckRefusal(slug, saveCheck(lim.reason))
		case errors.As(err, &instr):
			return stagedCheckRefusal(slug, saveCheck(fmt.Sprintf("SKILL.md exceeds the instruction limit of %s bytes (%d bytes); reduce it and retry", formatCount(MaxSkillMarkdownBytes), instr.n)))
		}
		return stagedCheckStorage(slug, err)
	}
	if res.special != nil {
		return stagedCheckRefusal(slug, saveCheck(unsupportedEntryReason(*res.special)))
	}
	for _, e := range res.entries {
		if r := validateRelPath(e.Path, true); r != nil {
			return stagedCheckRefusal(slug, r)
		}
	}
	entries := res.entryMap()
	if r := validateState(slug, entries, stagedMetadata); r != nil {
		return stagedCheckRefusal(slug, r)
	}
	secrets, r := loadSecrets()
	if r != nil {
		return stagedCheckRefusal(slug, r)
	}
	if r := secrets.scan(entries); r != nil {
		return stagedCheckRefusal(slug, r)
	}
	return nil
}

func stagedCheckRefusal(slug string, r *refusal) error {
	return &ChangeError{Code: r.code, Text: refusalText(slug, r)}
}

func stagedCheckStorage(slug string, err error) error {
	return &ChangeError{Code: ErrStorage, Text: fmt.Sprintf("the change to '%s' was not saved: %v", slug, err), cause: err}
}
