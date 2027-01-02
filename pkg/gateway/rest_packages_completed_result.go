package gateway

import (
	"encoding/json"
	"errors"
	"fmt"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// saveCompletedResult keeps the display metadata with the existing done
// journal. This is separate from the baselines and never drives an inverse.
func (p *packageApplyRun) saveCompletedResult(res *gen.PackageImportResult) {
	j := p.importJournal(omnpkg.JournalDone)
	raw, encodeErr := json.Marshal(res)
	if encodeErr == nil {
		j.CompletedResult = raw
	}
	if err := errors.Join(encodeErr, omnpkg.WriteJournal(p.stagingDir, j)); err != nil {
		logsafeWarn("packages: save the completed import result", "staging_id", p.stagingID, "error", err)
		p.warnings = append(p.warnings, packageWarning{
			Code: omnpkg.WarnResultUnavailable, Message: "The import finished, but its item details could not be saved. Keep this page open to see them.",
		})
		p.fillResult(res)
	}
}

// completedPackageResult distinguishes an unreadable result from a journal
// written before the result was saved.
func completedPackageResult(j omnpkg.JournalFile) (gen.PackageImportResult, bool, error) {
	if len(j.CompletedResult) == 0 {
		return gen.PackageImportResult{}, false, nil
	}
	var res *gen.PackageImportResult
	if err := json.Unmarshal(j.CompletedResult, &res); err != nil {
		return gen.PackageImportResult{}, false, fmt.Errorf("decode the completed import result: %w", err)
	}
	if res == nil {
		return gen.PackageImportResult{}, false, errors.New("the completed import result is null")
	}
	return *res, true, nil
}
