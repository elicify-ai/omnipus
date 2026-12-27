package skills

import "path/filepath"

// SharedReads keeps what one request has read from the skill folders, so a
// request that asks for many agents reads each folder once. Create one per
// request and drop it with the request: it never notices a later change. It
// is not safe for concurrent use. A nil *SharedReads keeps nothing.
type SharedReads struct {
	folders  map[string][]SkillInfo        // by skills folder: its valid skills in listing order
	bodies   map[string]string             // by SKILL.md path: the text after the frontmatter
	verified map[string]sharedVerification // by skill folder
}

type sharedVerification struct {
	verified bool
	revision string
	err      error
}

// NewSharedReads returns an empty SharedReads.
func NewSharedReads() *SharedReads {
	return &SharedReads{
		folders:  map[string][]SkillInfo{},
		bodies:   map[string]string{},
		verified: map[string]sharedVerification{},
	}
}

func (r *SharedReads) folder(dir string) ([]SkillInfo, bool) {
	if r == nil {
		return nil, false
	}
	found, ok := r.folders[dir]
	return found, ok
}

func (r *SharedReads) keepFolder(dir string, found []SkillInfo) {
	if r != nil {
		r.folders[dir] = found
	}
}

func (r *SharedReads) keepBody(skillFile string, content []byte) {
	if r != nil {
		_, r.bodies[skillFile] = splitFrontmatter(string(content))
	}
}

// LoadSkillFile is the package function LoadSkillFile, answered from the read
// that listed the skill when there was one.
func (r *SharedReads) LoadSkillFile(path string) (string, bool) {
	if r != nil {
		if body, ok := r.bodies[path]; ok {
			return body, true
		}
	}
	return LoadSkillFile(path)
}

// SkillVerified is the package function SkillVerified, which hashes the whole
// skill folder, run once per skill. An error is kept too, so every agent that
// asks is told.
func (r *SharedReads) SkillVerified(skillsDir, slug string) (verified bool, revision string, err error) {
	if r == nil {
		return SkillVerified(skillsDir, slug)
	}
	dir := filepath.Join(skillsDir, slug)
	v, ok := r.verified[dir]
	if !ok {
		v.verified, v.revision, v.err = SkillVerified(skillsDir, slug)
		r.verified[dir] = v
	}
	return v.verified, v.revision, v.err
}
