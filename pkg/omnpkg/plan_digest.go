package omnpkg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// PlanDigestRow is one plan row as the plan digest sees it (D8-5, B8R-03,
// CA ruling 145 item 1). Every field is part of the digest, an empty one
// included.
type PlanDigestRow struct {
	Ref            string
	Action         string // add, replace, merge
	TargetID       string
	TargetRevision string
	ProposedName   string
}

// planDigestInput is the canonical JSON the digest hashes. Field order is
// fixed by the struct; rows are arrays in the order ref, action, target_id,
// target_revision, proposed_name.
type planDigestInput struct {
	PackageSHA256 string      `json:"package_sha256"`
	Mode          string      `json:"mode"`
	Rows          [][5]string `json:"rows"`
}

// PlanDigest returns the plan_digest of one preview (D8-5, CA ruling 145
// item 1): the lowercase hex sha256 of the canonical JSON
// {"package_sha256":…,"mode":…,"rows":[[ref,action,target_id,target_revision,proposed_name],…]}
// with the rows sorted by Ref and every value present, empty ones included.
// It reads nothing but its arguments, so install state outside them does not
// change it, and neither does the arrival order of rows with different refs.
// The sort is stable and on Ref only (sort.SliceStable, ruling 145 item 1):
// rows with the same Ref (never in a valid plan, CheckDecisions refuses
// duplicate refs) keep their arrival order.
func PlanDigest(packageSHA256, mode string, rows []PlanDigestRow) string {
	in := planDigestInput{PackageSHA256: packageSHA256, Mode: mode, Rows: make([][5]string, 0, len(rows))}
	for _, r := range rows {
		in.Rows = append(in.Rows, [5]string{r.Ref, r.Action, r.TargetID, r.TargetRevision, r.ProposedName})
	}
	sort.SliceStable(in.Rows, func(i, j int) bool { return in.Rows[i][0] < in.Rows[j][0] })
	// Marshalling strings, fixed-size string arrays and a struct of them
	// cannot fail.
	canonical, err := json.Marshal(in)
	if err != nil {
		panic("omnpkg: plan digest input not encodable: " + err.Error())
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}
