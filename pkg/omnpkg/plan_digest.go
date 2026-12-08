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
// It reads nothing but its arguments, so the order rows arrive in and any
// install state outside them do not change it. Rows with the same Ref (never
// in a valid plan) are ordered by their other fields, so the result never
// depends on arrival order.
func PlanDigest(packageSHA256, mode string, rows []PlanDigestRow) string {
	in := planDigestInput{PackageSHA256: packageSHA256, Mode: mode, Rows: make([][5]string, 0, len(rows))}
	for _, r := range rows {
		in.Rows = append(in.Rows, [5]string{r.Ref, r.Action, r.TargetID, r.TargetRevision, r.ProposedName})
	}
	sort.Slice(in.Rows, func(i, j int) bool {
		a, b := in.Rows[i], in.Rows[j]
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return false
	})
	// Marshalling strings, fixed-size string arrays and a struct of them
	// cannot fail.
	canonical, err := json.Marshal(in)
	if err != nil {
		panic("omnpkg: plan digest input not encodable: " + err.Error())
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}
