//go:build unix

package skills

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func TestProjectInstructions_RejectLinks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		link   func(string, string) error
	}{
		{"relative_home", "project/home/note", func(_, path string) error {
			return os.Symlink("home/note", path)
		}},
		{"hard_outside", "outside", os.Link},
		{"hard_home", "project/home/note", os.Link},
		{"absolute_outside", "outside", os.Symlink},
		{"absolute_inside", "project/other", os.Symlink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := resolvedMountDir(t)
			root := filepath.Join(dir, "project")
			home := filepath.Join(root, "home")
			require.NoError(t, os.MkdirAll(home, 0o700))
			target := filepath.Join(dir, tc.target)
			require.NoError(t, os.WriteFile(target, []byte("blue meadow"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("green hill"), 0o600))
			require.NoError(t, tc.link(target, filepath.Join(root, "CLAUDE.md")))

			content, name, ok := SelectProjectInstructionFile(root, home)
			want, file := "green hill", "AGENTS.md"
			if strings.HasPrefix(tc.name, "hard") {
				want, file = "blue meadow", "CLAUDE.md"
			}
			assert.True(t, ok)
			assert.Equal(t, want, content)
			assert.Equal(t, file, name)
			composed, truncated := ComposeProjectInstructions([]ProjectInstructionMount{{Name: "m", Root: root}}, home)
			assert.Equal(t, "### m\n\n"+want, composed)
			assert.False(t, truncated)
		})
	}
}

func TestProjectInstructions_AllowRelativeLink(t *testing.T) {
	for _, location := range []string{"home", "project/home"} {
		t.Run(location, func(t *testing.T) {
			dir := resolvedMountDir(t)
			root := filepath.Join(dir, "project")
			home := filepath.Join(dir, location)
			require.NoError(t, os.MkdirAll(home, 0o700))
			require.NoError(t, os.MkdirAll(root, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("green hill"), 0o600))
			require.NoError(t, os.Symlink("AGENTS.md", filepath.Join(root, "CLAUDE.md")))

			content, name, ok := SelectProjectInstructionFile(root, home)
			require.True(t, ok)
			if location == "project/home" {
				assert.Equal(t, "AGENTS.md", name)
			} else {
				assert.Equal(t, "CLAUDE.md", name)
			}
			assert.Equal(t, "green hill", content)
			composed, truncated := ComposeProjectInstructions([]ProjectInstructionMount{{Name: "m", Root: root}}, home)
			assert.Equal(t, "### m\n\ngreen hill", composed)
			assert.False(t, truncated)
		})
	}
}

func TestMountPaths(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root := filepath.Join(home, "project")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "docs"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "docs", "x.md"), []byte("blue"), 0o600))
	path := filepath.Join(root, "CLAUDE.md")
	require.NoError(t, os.Symlink("docs/x.md", path))
	body, _, ok := SelectProjectInstructionFile(root, home)
	require.True(t, ok)
	require.Equal(t, "blue", body)

	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	defer logger.DisableFileLogging()
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Symlink("home/note", path))
	require.NoError(t, os.Mkdir(filepath.Join(root, "home"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "home", "note"), []byte("green"), 0o600))
	_, _, ok = SelectProjectInstructionFile(root, filepath.Join(root, "home"))
	require.False(t, ok)
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.NotContains(t, string(log), "green")
	require.Contains(t, string(log), "link or path outside allowed folder")
}

func TestMountSkillFolder(t *testing.T) {
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.Mkdir(filepath.Join(root, "garden"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "garden", "SKILL.md"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("../../garden", filepath.Join(dir, "leaf")))
	require.NoError(t, os.Symlink("../../garden", filepath.Join(dir, ".hidden")))
	mount := ProjectMount{Name: "garden-mount", Root: root, Home: t.TempDir()}
	checkLinkedEntry(t, mount, dir, "leaf")
	mount.Home = filepath.Join(root, "home")
	require.NoError(t, os.Mkdir(mount.Home, 0o700))
	checkLinkedEntry(t, mount, dir, "leaf")
}

func checkLinkedEntry(t *testing.T, mount ProjectMount, dir, slug string) {
	t.Helper()
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	CaptureOpenProbe = func(_, path string) {
		require.NotEqual(t, filepath.Join(dir, slug, "SKILL.md"), path)
	}
	defer func() { CaptureOpenProbe = nil }()

	mounts := []ProjectMount{mount}
	shelf, _, err := MergeProjectSkillsChecked(mounts)
	require.NoError(t, err)
	for _, name := range []string{"", slug} {
		list, _, err := LookupProjectSkillChecked(mounts, name)
		require.NoError(t, err)
		if name == "" {
			require.Equal(t, shelf, list)
		} else {
			require.Empty(t, list)
		}
	}
	if slug == "leaf" {
		require.Empty(t, shelf)
	} else {
		require.Len(t, shelf, 1)
		require.Contains(t, shelf, "leaf")
	}
	require.Equal(t, 3, strings.Count(log.String(), "level=WARN"))
	require.Contains(t, log.String(), "mount="+mount.Name)
	require.Contains(t, log.String(), "dir="+dir)
	require.Contains(t, log.String(), "entry="+slug)
	require.NotContains(t, log.String(), ".hidden")
	require.NotContains(t, log.String(), "../../garden")
}

func TestProjectEntries(t *testing.T) {
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "note"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("note", filepath.Join(dir, "reed")))
	require.NoError(t, os.Symlink("missing", filepath.Join(dir, "fern")))
	mount := ProjectMount{Root: root, Home: t.TempDir()}
	shelf, _, err := MergeProjectSkillsChecked([]ProjectMount{mount})
	require.NoError(t, err)
	require.Empty(t, shelf)
}

func resolvedMountDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return root
}

func checkProjectListWarning(t *testing.T, mounts []ProjectMount, dir string) string {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	shelf, _, err := LookupProjectSkillChecked(mounts, "")
	logger.DisableFileLogging()
	require.NoError(t, err)
	require.Len(t, shelf, 1)
	require.Contains(t, shelf, "leaf")
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(log), filepath.Join(dir, "linked", "SKILL.md"))
	require.Contains(t, string(log), fspolicy.ErrUnsafePath.Error())
	return string(log)
}

func TestAbsoluteSkillLink(t *testing.T) {
	root := resolvedMountDir(t)
	mounts := []ProjectMount{{Root: root, Home: t.TempDir()}}
	dir := filepath.Join(root, ".claude", "skills")
	writeSkillFile(t, dir, "leaf", "blue")
	target := writeSkillFile(t, filepath.Join(root, "garden"), "private-note", "red")
	linked := filepath.Join(dir, "linked")
	require.NoError(t, os.Mkdir(linked, 0o700))
	require.NoError(t, os.Symlink(target, filepath.Join(linked, "SKILL.md")))

	shelf, _, err := MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.NotContains(t, shelf, "linked")
	shelf, _ = MergeProjectSkills(mounts)
	require.NotContains(t, shelf, "linked")

	log := checkProjectListWarning(t, mounts, dir)
	require.NotContains(t, log, "private-note")
	_, _, err = LookupProjectSkillChecked(mounts, "linked")
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.NotErrorIs(t, err, os.ErrNotExist)
	require.NotContains(t, err.Error(), "private-note")
}

func TestProjectSkillLinkRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		link   string
		target string
	}{
		{"sibling", "../garden/note.md", "../garden/note.md"},
		{"control", ".versions/note.md", ".versions/note.md"},
		{"folder", "sub/note.md", "../garden/docs/note.md"},
		{"parent", "sub/../body.md", "../garden/body.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := resolvedMountDir(t)
			mounts := []ProjectMount{{Root: root, Home: resolvedMountDir(t)}}
			dir := filepath.Join(root, ".claude", "skills")
			writeSkillFile(t, dir, "leaf", "blue")
			path := writeSkillFile(t, dir, "linked", "green")
			skillDir := filepath.Dir(path)
			shelf, _, err := MergeProjectSkillsChecked(mounts)
			require.NoError(t, err)
			require.Contains(t, shelf, "linked")
			skill := shelf["linked"].Resolved()

			target := filepath.Join(skillDir, tc.target)
			require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
			const content = "---\nname: linked\ndescription: red\n---\nred"
			require.NoError(t, os.WriteFile(target, []byte(content), 0o600))
			if strings.HasPrefix(tc.link, "sub/") {
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "garden", "docs"), 0o700))
				require.NoError(t, os.Symlink("../garden/docs", filepath.Join(skillDir, "sub")))
			}
			if tc.name == "parent" {
				require.NoError(t, os.Rename(path, filepath.Join(skillDir, "body.md")))
			} else {
				require.NoError(t, os.Remove(path))
			}
			require.NoError(t, os.Symlink(tc.link, path))
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, content, string(data))

			shelf, _ = MergeProjectSkills(mounts)
			require.NotContains(t, shelf, "linked")
			shelf, _, err = MergeProjectSkillsChecked(mounts)
			require.ErrorIs(t, err, fspolicy.ErrRefused)
			require.NotContains(t, shelf, "linked")
			log := checkProjectListWarning(t, mounts, dir)
			require.Equal(t, 1, strings.Count(log, path))
			require.Contains(t, log, "Text read declined")
			require.NotContains(t, log, filepath.Base(target))
			_, _, err = LookupProjectSkillChecked(mounts, "linked")
			require.ErrorIs(t, err, fspolicy.ErrRefused)
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.NotContains(t, err.Error(), filepath.Base(target))
			body, ok := LoadSkillFile(skill)
			require.False(t, ok)
			require.Empty(t, body)
		})
	}
}

func TestProjectSkillLinkRevision(t *testing.T) {
	for _, link := range []string{"body.md", "docs/body.md"} {
		t.Run(link, func(t *testing.T) {
			root := resolvedMountDir(t)
			mounts := []ProjectMount{{Root: root, Home: resolvedMountDir(t)}}
			skillDir := filepath.Join(root, ".claude", "skills", "leaf")
			target := filepath.Join(skillDir, link)
			require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
			const header = "---\nname: leaf\ndescription: green\n---\n"
			require.NoError(t, os.WriteFile(target, []byte(header+"blue"), 0o600))
			require.NoError(t, os.Symlink(link, filepath.Join(skillDir, "SKILL.md")))

			shelf, _, err := MergeProjectSkillsChecked(mounts)
			require.NoError(t, err)
			require.Contains(t, shelf, "leaf")
			require.Equal(t, "green", shelf["leaf"].Description)
			skill := shelf["leaf"].Resolved()
			body, ok := LoadSkillFile(skill)
			require.True(t, ok)
			require.Equal(t, "blue", body)
			before, err := ContentRevision(skillDir)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(target, []byte(header+"red"), 0o600))
			after, err := ContentRevision(skillDir)
			require.NoError(t, err)
			require.NotEqual(t, before, after)
			body, ok = LoadSkillFile(skill)
			require.True(t, ok)
			require.Equal(t, "red", body)
		})
	}
}

func TestProjectSkillLinksWithHomeInMount(t *testing.T) {
	for _, kind := range []string{"file", "folder"} {
		t.Run(kind, func(t *testing.T) {
			root := resolvedMountDir(t)
			dir := filepath.Join(root, ".claude", "skills")
			if kind == "folder" {
				writeSkillFile(t, filepath.Join(root, "garden"), "leaf", "blue")
				require.NoError(t, os.Mkdir(filepath.Dir(dir), 0o700))
				require.NoError(t, os.Symlink("../garden", dir))
			} else {
				path := writeSkillFile(t, dir, "leaf", "blue")
				require.NoError(t, os.Rename(path, filepath.Join(filepath.Dir(path), "body.md")))
				require.NoError(t, os.Symlink("body.md", path))
			}

			mounts := []ProjectMount{{Root: root, Home: resolvedMountDir(t)}}
			shelf, _, err := MergeProjectSkillsChecked(mounts)
			require.NoError(t, err)
			require.Contains(t, shelf, "leaf")
			skill := shelf["leaf"].Resolved()
			body, ok := LoadSkillFile(skill)
			require.True(t, ok)
			require.Equal(t, "# leaf", strings.TrimSpace(body))

			mounts[0].Home = filepath.Join(root, "home")
			require.NoError(t, os.Mkdir(mounts[0].Home, 0o700))
			shelf, _ = MergeProjectSkills(mounts)
			require.NotContains(t, shelf, "leaf")
			_, _, err = MergeProjectSkillsChecked(mounts)
			require.ErrorIs(t, err, fspolicy.ErrRefused)
			_, _, err = LookupProjectSkillChecked(mounts, "leaf")
			require.ErrorIs(t, err, fspolicy.ErrRefused)
			skill.home = mounts[0].Home
			body, ok = LoadSkillFile(skill)
			require.False(t, ok)
			require.Empty(t, body)
		})
	}
}

func TestProjectListRefusals(t *testing.T) {
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	writeSkillFile(t, dir, "leaf", "blue")
	home := filepath.Join(root, ".omnipus")
	writeSkillFile(t, filepath.Join(home, "skills"), "private", "red")
	mounts := []ProjectMount{{Root: root, Home: home}}
	for _, slug := range []string{"", "leaf"} {
		shelf, _, err := LookupProjectSkillChecked(mounts, slug)
		require.NoError(t, err)
		require.Len(t, shelf, 1)
		require.Contains(t, shelf, "leaf")
	}
	checkLinkedFolder(t, true)
	linked := filepath.Join(dir, "linked")
	require.NoError(t, os.Mkdir(linked, 0o700))
	require.NoError(t, os.Symlink(filepath.Join(home, "skills", "private", "SKILL.md"), filepath.Join(linked, "SKILL.md")))
	checkProjectListWarning(t, mounts, dir)
	_, _, err := LookupProjectSkillChecked(mounts, "linked")
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.NotErrorIs(t, err, fspolicy.ErrInsideHome)
	_, _, err = MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
}

func TestProjectListExternalLink(t *testing.T) {
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	writeSkillFile(t, dir, "leaf", "blue")
	outside := t.TempDir()
	target := writeSkillFile(t, outside, "private", "red")
	home := t.TempDir()
	checkLinkedFolder(t, false)
	linked := filepath.Join(dir, "linked")
	require.NoError(t, os.Mkdir(linked, 0o700))
	require.NoError(t, os.Symlink(target, filepath.Join(linked, "SKILL.md")))
	mounts := []ProjectMount{{Root: root, Home: home}}
	checkProjectListWarning(t, mounts, dir)
	for _, slug := range []string{"", "leaf"} {
		shelf, _, err := LookupProjectSkillChecked(mounts, slug)
		require.NoError(t, err)
		require.Len(t, shelf, 1)
		require.Contains(t, shelf, "leaf")
	}
	_, _, err := LookupProjectSkillChecked(mounts, "linked")
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	_, _, err = MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
}

func checkLinkedFolder(t *testing.T, insideHome bool) {
	t.Helper()
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	writeSkillFile(t, dir, "leaf", "blue")
	home, target := t.TempDir(), t.TempDir()
	if insideHome {
		home = filepath.Join(root, ".omnipus")
		require.NoError(t, os.Mkdir(home, 0o700))
		target = home
	}
	require.NoError(t, os.Symlink(target, filepath.Join(dir, "linked")))
	checkLinkedEntry(t, ProjectMount{Name: "m", Root: root, Home: home}, dir, "linked")
}

func TestProjectSkillFolderIsHome(t *testing.T) {
	root := resolvedMountDir(t)
	dir := filepath.Join(root, ".claude", "skills")
	writeSkillFile(t, dir, "leaf", "blue")
	private := writeSkillFile(t, dir, "reed", "red")
	mounts := []ProjectMount{{Root: root, Home: filepath.Dir(private)}}
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	defer logger.DisableFileLogging()
	for _, name := range []string{"", "merge", "leaf", "reed"} {
		var shelf ProjectShelf
		var err error
		if name == "merge" {
			shelf, _, err = MergeProjectSkillsChecked(mounts)
		} else {
			shelf, _, err = LookupProjectSkillChecked(mounts, name)
		}
		require.NoError(t, err, name)
		require.NotContains(t, shelf, "reed")
		if name == "reed" {
			require.Empty(t, shelf)
		} else {
			require.Len(t, shelf, 1)
			require.Contains(t, shelf, "leaf")
		}
	}
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(log), private)
	require.Contains(t, string(log), fspolicy.ErrInsideHome.Error())
}

func TestMountSwaps(t *testing.T) {
	for _, kind := range []string{"instruction file", "instruction folder", "skill file", "skill folder"} {
		t.Run(kind, func(t *testing.T) {
			root := filepath.Join(resolvedMountDir(t), "project")
			home := filepath.Join(root, "home")
			require.NoError(t, os.MkdirAll(home, 0o700))
			name := "CLAUDE.md"
			skill := strings.HasPrefix(kind, "skill")
			if skill {
				name = ".claude/skills/leaf/SKILL.md"
			}
			path := filepath.Join(root, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			require.NoError(t, os.WriteFile(path, []byte("blue"), 0o600))
			target := filepath.Join(home, filepath.Base(path))
			require.NoError(t, os.WriteFile(target, []byte("green"), 0o600))
			if strings.HasSuffix(kind, "folder") {
				if skill {
					path = filepath.Dir(path)
				} else {
					path = root
				}
				target = filepath.Join(home, "private")
				if !skill {
					target = filepath.Join(root+".old", "home", "private")
				}
				privateFile := filepath.Join(home, "private", filepath.Base(name))
				require.NoError(t, os.MkdirAll(filepath.Dir(privateFile), 0o700))
				require.NoError(t, os.WriteFile(privateFile, []byte("green"), 0o600))
			}
			defer func() { fspolicy.BeforeOpenComponent = nil }()
			fspolicy.BeforeOpenComponent = func(component string) {
				if component == filepath.Base(path) {
					require.NoError(t, os.Rename(path, path+".old"))
					require.NoError(t, os.Symlink(target, path))
					fspolicy.BeforeOpenComponent = nil
				}
			}
			if skill {
				body, ok := LoadSkillFile(ResolvedSkill{Shelf: ShelfProject, Path: filepath.Join(root, name), mountRoot: root, home: home})
				require.False(t, ok)
				require.Empty(t, body)
			} else {
				body, _, ok := SelectProjectInstructionFile(root, home)
				require.False(t, ok)
				require.Empty(t, body)
			}
			require.Nil(t, fspolicy.BeforeOpenComponent)
			_, err := os.Stat(filepath.Join(root, name))
			require.NoError(t, err)
		})
	}
}

func TestProjectLookup(t *testing.T) {
	root := resolvedMountDir(t)
	writeSkillFile(t, filepath.Join(root, ".claude", "skills"), "leaf", "blue")
	path := filepath.Join(root, ".omnipus", "skills", "leaf", "SKILL.md")
	require.NoError(t, os.MkdirAll(path, 0o700))
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	_, _, err := LookupProjectSkillChecked([]ProjectMount{{Root: root, Home: t.TempDir()}}, "leaf")
	logger.DisableFileLogging()
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.NotContains(t, err.Error(), path)
	log, readErr := os.ReadFile(logPath)
	require.NoError(t, readErr)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.Contains(t, string(log), "not a regular file")
}

func TestProjectFolder(t *testing.T) {
	root := resolvedMountDir(t)
	outside := t.TempDir()
	writeSkillFile(t, outside, "leaf", "blue")
	require.NoError(t, os.Mkdir(filepath.Join(root, ".claude"), 0o700))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, ".claude", "skills")))
	mounts := []ProjectMount{{Root: root, Home: t.TempDir()}}
	shelf, _, err := MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.Empty(t, shelf)
	shelf, _ = MergeProjectSkills(mounts)
	require.Empty(t, shelf)
}

func TestProjectMountRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home")
	root := filepath.Join(base, "mount")
	writeSkillFile(t, filepath.Join(home, ".claude", "skills"), "leaf", "blue")
	require.NoError(t, os.Symlink(home, root))
	t.Setenv("OMNIPUS_HOME", home)
	found, _ := DiscoverProjectSkills("m", root)
	require.Empty(t, found)
	mount := ProjectMount{Name: "m", Root: root, Home: home}
	shelf, _, err := LookupProjectSkillChecked([]ProjectMount{mount}, "")
	require.Empty(t, shelf)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.ErrorContains(t, err, "project folder unavailable")
	mount.Root = home
	mounts := []ProjectMount{mount}
	shelf, _, err = MergeProjectSkillsChecked(mounts)
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	require.Empty(t, shelf)
	_, err = ProjectSkillSlugs(mounts)
	require.ErrorContains(t, err, "project folder unavailable")
	_, _, err = LookupProjectSkillChecked(mounts, "leaf")
	require.ErrorContains(t, err, "project folder unavailable")
	shelf, _, err = LookupProjectSkillChecked(mounts, "")
	require.NoError(t, err)
	require.Empty(t, shelf)
}

func TestProjectMountInsideHome(t *testing.T) {
	home := resolvedMountDir(t)
	t.Setenv("OMNIPUS_HOME", home)
	root := filepath.Join(home, "project")
	writeSkillFile(t, filepath.Join(root, ".claude", "skills"), "leaf", "blue")
	mounts := []ProjectMount{{Name: "m", Root: root, Home: home}}
	t.Run("discover", func(t *testing.T) {
		found, _ := DiscoverProjectSkills("m", root)
		require.Len(t, found, 1)
		require.Equal(t, "leaf", found[0].ID)
	})
	t.Run("list", func(t *testing.T) {
		shelf, _, err := LookupProjectSkillChecked(mounts, "")
		require.NoError(t, err)
		require.Contains(t, shelf, "leaf")
	})
	t.Run("merge", func(t *testing.T) {
		shelf, _, err := MergeProjectSkillsChecked(mounts)
		require.NoError(t, err)
		require.Contains(t, shelf, "leaf")
	})
	t.Run("slugs", func(t *testing.T) {
		slugs, err := ProjectSkillSlugs(mounts)
		require.NoError(t, err)
		require.Contains(t, slugs, "leaf")
	})
}
