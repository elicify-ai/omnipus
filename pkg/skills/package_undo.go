package skills

// Person-undo and presence helpers for imported skills (#1094 slice B3;
// spec-b3-skills r6 B3S-21, B3S-21b, B3S-23; base U2f). Both read inside one
// mutation lock after settling skills/.swap leftovers, as RemoveImportedSkill
// does.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Keys of SkillParts besides the per-file ones (base U2f: per file, plus the
// content revision and the generation).
const (
	SkillPartRevision   = "#revision"
	SkillPartGeneration = "#generation"
)

// SkillParts returns the person-undo parts of skill slug (B3S-21b, U2f): one
// key per non-control entry (its relative path; the hash covers the
// executable bit and the bytes, the link target, or the special type), plus
// SkillPartRevision (ContentRevision) and SkillPartGeneration. An absent
// folder gives an empty map.
func SkillParts(root, historyRoot, slug string) (map[string]string, error) {
	if !ValidSlug(slug) {
		return nil, invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var parts map[string]string
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("read skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		parts, runErr = skillPartsLocked(filepath.Join(root, slug))
		return nil
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return parts, runErr
}

func skillPartsLocked(dir string) (map[string]string, error) {
	parts := map[string]string{}
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return parts, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return parts, nil
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil || rel == "." {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if isControlEntry(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		sum, hashErr := partHash(p, d)
		if hashErr != nil {
			return hashErr
		}
		parts[rel] = sum
		return nil
	})
	if err != nil {
		return nil, err
	}
	rev, err := ContentRevision(dir)
	if err != nil {
		return nil, err
	}
	gen, err := ReadGeneration(dir)
	if err != nil {
		return nil, err
	}
	parts[SkillPartRevision] = rev
	parts[SkillPartGeneration] = gen
	return parts, nil
}

func partHash(p string, d fs.DirEntry) (string, error) {
	fi, err := d.Info()
	if err != nil {
		return "", err
	}
	h := sha256.New()
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(p)
		if err != nil {
			return "", err
		}
		h.Write([]byte("link\x00" + target))
	case fi.Mode().IsRegular():
		if fi.Mode()&0o111 != 0 {
			h.Write([]byte("exec\x00"))
		} else {
			h.Write([]byte("file\x00"))
		}
		f, err := os.Open(p)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return "", err
		}
	default:
		h.Write([]byte("special\x00" + fi.Mode().Type().String()))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ImportedSkillLive reports whether slug's folder is live and its generation
// (B3S-23: Present needs only the folder at the recorded generation; a later
// edit does not change the answer).
func ImportedSkillLive(root, historyRoot, slug string) (present bool, generation string, err error) {
	if !ValidSlug(slug) {
		return false, "", invalidInput("%q is not a valid skill name", slug)
	}
	root = filepath.Clean(root)
	var runErr error
	lockErr := WithMutationLock(root, func() error {
		if errs := recoverSwaps(root, historyRoot); len(errs) > 0 {
			runErr = fmt.Errorf("read skill %q: settle interrupted changes: %w", slug, errors.Join(errs...))
			return nil
		}
		info, err := os.Lstat(filepath.Join(root, slug))
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				runErr = err
			}
			return nil
		}
		if !info.IsDir() {
			return nil
		}
		present = true
		generation, runErr = ReadGeneration(filepath.Join(root, slug))
		return nil
	})
	if lockErr != nil {
		return false, "", lockErr
	}
	return present, generation, runErr
}
