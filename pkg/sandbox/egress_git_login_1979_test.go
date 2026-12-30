//go:build !windows

package sandbox_test

// Issue #1979: a run reaches a git server through Omnipus's network proxy with
// the run's own proxy login, and git's credential helpers are not given that
// login to keep. The rule is an empty helper list for the proxy's address and
// port only, added after the git settings already in the environment. Logins
// for other hosts are stored and given as before.
//
// Everything stays on this machine and every login here is a made-up word.
// cloneToken1979 stands in for the run's proxy login; the child receives it
// through sandbox.ChildProxyURL.

import (
	"context"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

const (
	// loginServer1979 is what the repository server asks for.
	loginServer1979 = "person:fake-server-login"
	// loginOther1979 is a login the person had stored for another host.
	loginOther1979 = "person:fake-other-login"
	// loginConnectedToken1979 is the token behind the connected GitHub login.
	loginConnectedToken1979 = "tok_valid_67890"
)

// loginConnected1979 is what a command receives for a connected GitHub login:
// the program variables and git's login settings, resolved by the product from a
// credential store that holds a made-up token.
func loginConnected1979(t *testing.T) *programs.ResolvedPrograms {
	t.Helper()
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.UnlockWithKey([]byte(strings.Repeat("I", 32))); err != nil {
		t.Fatalf("setup: unlock the credential store: %v", err)
	}
	t.Cleanup(store.Close)
	reference := programs.TokenReference("github")
	if _, err := store.CommitProgramCredential(reference, loginConnectedToken1979, nil); err != nil {
		t.Fatalf("setup: store the connected login: %v", err)
	}
	cfg := &config.Config{Agents: config.AgentsConfig{List: []config.AgentConfig{
		{ID: "dev", Programs: []string{"github"}},
	}}}
	cfg.Programs.WebChatAllowed = true
	turn, err := programs.Resolve(cfg, store, nil,
		programs.TurnRequest{AgentID: "dev", Provenance: bus.NewProvenance(bus.OriginWeb)})
	if err != nil {
		t.Fatalf("setup: resolve the connected login: %v", err)
	}
	settings := turn.GitEnv()
	if len(settings) == 0 {
		t.Fatal("setup: the connected GitHub login gives git no settings")
	}
	set := turn.Attachment(settings)
	return &set
}

// loginSettings1979 returns the git settings a connected login attaches and how
// many entries they hold.
func loginSettings1979(t *testing.T, set *programs.ResolvedPrograms) (map[string]string, int) {
	t.Helper()
	vars := loginVars1979(strings.Join(set.Env, "\n"))
	count, err := strconv.Atoi(vars["GIT_CONFIG_COUNT"])
	if err != nil || count == 0 {
		t.Fatalf("setup: the connected login sets GIT_CONFIG_COUNT=%q, want a number above 0", vars["GIT_CONFIG_COUNT"])
	}
	return vars, count
}

// wantLoginSettingsKept1979 checks that every git setting of the connected login
// is still the one the child gets.
func wantLoginSettingsKept1979(t *testing.T, vars, login map[string]string) {
	t.Helper()
	for name, want := range login {
		if !strings.HasPrefix(name, "GIT_CONFIG_KEY_") && !strings.HasPrefix(name, "GIT_CONFIG_VALUE_") {
			continue
		}
		if got, set := vars[name]; !set || got != want {
			t.Errorf("%s = %q (set: %v), want the connected login's setting %q", name, got, set, want)
		}
	}
}

// newLoginRemote1979 is the clone fixture with a repository server that asks for
// its own login, so a successful clone gives git a second login to keep.
func newLoginRemote1979(t *testing.T) *cloneRemote1979 {
	t.Helper()
	src := t.TempDir()
	gitNet1979Repo(t, src)
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitNet1979(t, src, "add", "readme.txt")
	gitNet1979(t, src, "-c", "user.email=fixture@example.invalid", "-c", "user.name=Fixture", "commit", "-q", "-m", "one")
	root := t.TempDir()
	bare := filepath.Join(root, "project.git")
	gitNet1979(t, root, "clone", "-q", "--bare", src, bare)
	gitNet1979(t, bare, "update-server-info")

	remote := &cloneRemote1979{}
	files := http.FileServer(http.Dir(root))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user+":"+password != loginServer1979 {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Forwarded-For") != "" {
			remote.proxied.Add(1)
		} else {
			remote.direct.Add(1)
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	remote.url = "http://" + loginServer1979 + "@[" + cloneHost1979 + "]:" + address.Port() + "/project.git"
	return remote
}

// loginStore1979 is a git credential helper setting that keeps logins in file.
func loginStore1979(file string) string {
	return "store --file='" + file + "'"
}

// loginHome1979 is an empty home folder whose git configuration keeps logins in
// a file inside it.
func loginHome1979(t *testing.T) (home, store string) {
	t.Helper()
	home = t.TempDir()
	store = filepath.Join(home, "stored-logins")
	config := "[credential]\n\thelper = \"" + loginStore1979(store) + "\"\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, store
}

// loginEnv1979 is the environment of a run whose git reads only the
// configuration under home and never prompts.
func loginEnv1979(home string, extra ...string) []string {
	return append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, "xdg"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
	}, extra...)
}

// loginRun1979 runs argv on the product's launch path and wants exit 0.
func loginRun1979(t *testing.T, home string, env []string, lim sandbox.Limits, argv ...string) sandbox.Result {
	t.Helper()
	lim.WorkspaceDir, lim.TimeoutSeconds = home, 60
	res, err := sandbox.Run(context.Background(), argv, env, lim)
	if err != nil {
		t.Fatalf("sandbox.Run %s: %v", argv[0], err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("setup: %s exit code %d:\n%s", argv[0], res.ExitCode,
			strings.ReplaceAll(string(res.Stderr), cloneToken1979, "<proxy login>"))
	}
	return res
}

// loginClone1979 clones remote through the proxy into home and returns the
// clone's folder.
func loginClone1979(t *testing.T, remote *cloneRemote1979, proxy *sandbox.EgressProxy, home string, extraEnv ...string) string {
	t.Helper()
	dest := filepath.Join(home, "clone")
	loginRun1979(t, home, loginEnv1979(home, extraEnv...),
		sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979},
		"git", "clone", remote.url, dest)
	if p, d := remote.proxied.Load(), remote.direct.Load(); p == 0 || d != 0 {
		t.Fatalf("setup: repository server saw %d requests through the proxy and %d direct ones; want all through the proxy", p, d)
	}
	return dest
}

// loginFile1979 reads a file that must exist.
func loginFile1979(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(path), err)
	}
	return string(data)
}

// noProxyLoginUnder1979 fails when any file under dir holds part of the run's
// proxy login.
func noProxyLoginUnder1979(t *testing.T, dir string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		noCredential1979(t, "the file "+name, string(data), cloneToken1979)
		return nil
	})
	if err != nil {
		t.Fatalf("read the files under %s: %v", dir, err)
	}
	if files == 0 {
		t.Fatalf("setup: no file under %s to look into", dir)
	}
}

func TestGitProxyLogin_1979_CloneDoesNotStoreTheProxyLogin(t *testing.T) {
	remote, proxy := newLoginRemote1979(t), cloneProxy1979(t)
	home, _ := loginHome1979(t)
	loginClone1979(t, remote, proxy, home)
	noProxyLoginUnder1979(t, home)
}

func TestGitProxyLogin_1979_CloneStillStoresAnotherHostsLogin(t *testing.T) {
	remote, proxy := newLoginRemote1979(t), cloneProxy1979(t)
	home, store := loginHome1979(t)
	loginClone1979(t, remote, proxy, home)
	if stored := loginFile1979(t, store); !strings.Contains(stored, loginServer1979+"@") {
		t.Errorf("the person's helper did not store the repository server's login; stored %d lines", strings.Count(stored, "\n"))
	}
}

// A setting already in git's environment keeps working beside the empty helper
// list: here it names the clone's remote.
func TestGitProxyLogin_1979_SettingAlreadyInTheEnvironmentStillApplies(t *testing.T) {
	remote, proxy := newLoginRemote1979(t), cloneProxy1979(t)
	home, _ := loginHome1979(t)
	dest := loginClone1979(t, remote, proxy, home,
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=clone.defaultRemoteName", "GIT_CONFIG_VALUE_0=fixture-remote")
	if config := loginFile1979(t, filepath.Join(dest, ".git", "config")); !strings.Contains(config, `[remote "fixture-remote"]`) {
		t.Errorf("the setting from the environment did not apply: no remote named fixture-remote")
	}
	noProxyLoginUnder1979(t, home)
}

// A repository's own helper is not given the proxy login on a fetch either.
func TestGitProxyLogin_1979_FetchWithTheRepositorysOwnHelperStoresNoProxyLogin(t *testing.T) {
	remote, proxy := newLoginRemote1979(t), cloneProxy1979(t)
	home := t.TempDir()
	dest := loginClone1979(t, remote, proxy, home)
	store := filepath.Join(home, "repository-logins")
	gitNet1979(t, dest, "config", "credential.helper", loginStore1979(store))

	before := remote.proxied.Load()
	loginRun1979(t, home, loginEnv1979(home),
		sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979},
		"git", "-C", dest, "fetch", "origin")
	if remote.proxied.Load() == before {
		t.Fatal("setup: the fetch sent no request through the proxy")
	}
	if stored := loginFile1979(t, store); !strings.Contains(stored, loginServer1979+"@") {
		t.Fatalf("setup: the repository's own helper did not store the server's login")
	}
	noProxyLoginUnder1979(t, home)
}

func TestGitProxyLogin_1979_StoredLoginForAnotherHostIsStillGiven(t *testing.T) {
	proxy := cloneProxy1979(t)
	home, store := loginHome1979(t)
	if err := os.WriteFile(store, []byte("https://"+loginOther1979+"@github.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := loginRun1979(t, home, loginEnv1979(home),
		sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979},
		"sh", "-c", `printf 'protocol=https\nhost=github.example\n\n' | git credential fill`)
	for _, want := range []string{"username=person\n", "password=fake-other-login\n"} {
		if !strings.Contains(string(res.Stdout), want) {
			t.Errorf("git credential fill for github.example does not give %q:\n%s", want, res.Stdout)
		}
	}
}

// A connected git login attached to the command keeps working, and the proxy
// login is still not stored.
func TestGitProxyLogin_1979_CloneWithAConnectedLoginStoresNoProxyLogin(t *testing.T) {
	set := loginConnected1979(t)
	remote, proxy := newLoginRemote1979(t), cloneProxy1979(t)
	home, store := loginHome1979(t)
	res := loginRun1979(t, home, loginEnv1979(home),
		sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979, Programs: set},
		"sh", "-c", `git clone "$1" "$2" && printf 'protocol=https\nhost=github.com\n\n' | git credential fill`,
		"sh", remote.url, filepath.Join(home, "clone"))
	if p, d := remote.proxied.Load(), remote.direct.Load(); p == 0 || d != 0 {
		t.Fatalf("setup: repository server saw %d requests through the proxy and %d direct ones; want all through the proxy", p, d)
	}
	if stored := loginFile1979(t, store); !strings.Contains(stored, loginServer1979+"@") {
		t.Fatalf("setup: the person's helper stored no login, so it shows nothing about the proxy login")
	}
	answer := loginVars1979(string(res.Stdout))
	if answer["username"] != "x-access-token" || answer["password"] == "" {
		t.Errorf("git is not given the connected login for github.com: username %q, password set: %v",
			answer["username"], answer["password"] != "")
	}
	noProxyLoginUnder1979(t, home)
}

// With a connected login attached, the entry for the proxy still comes last and
// the login's own settings are kept.
func TestGitProxyLogin_1979_SettingsWithAConnectedLogin(t *testing.T) {
	set := loginConnected1979(t)
	login, count := loginSettings1979(t, set)
	proxy := cloneProxy1979(t)
	home := t.TempDir()
	lim := sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979, Programs: set}
	vars := loginVars1979(string(loginRun1979(t, home, loginEnv1979(home), lim, "env").Stdout))
	wantProxyHelperSetting1979(t, vars, proxy.Addr(), count, "")
	wantLoginSettingsKept1979(t, vars, login)
}

// loginVars1979 is the environment a child process sees, from the output of env.
func loginVars1979(output string) map[string]string {
	vars := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			vars[name] = value
		}
	}
	return vars
}

// wantProxyHelperSetting1979 checks the settings git gets. With index >= 0, the
// one entry for the proxy's address is the last one, at that index, with an
// empty value. With index < 0 there is no such entry and the count is wantCount.
func wantProxyHelperSetting1979(t *testing.T, vars map[string]string, proxyAddr string, index int, wantCount string) {
	t.Helper()
	key := "credential.http://" + proxyAddr + ".helper"
	var at []string
	for name, value := range vars {
		if strings.HasPrefix(name, "GIT_CONFIG_KEY_") && value == key {
			at = append(at, strings.TrimPrefix(name, "GIT_CONFIG_KEY_"))
		}
	}
	if index >= 0 {
		n := strconv.Itoa(index)
		if len(at) != 1 || at[0] != n {
			t.Errorf("entries %q for %s, want exactly one, at index %s", at, key, n)
		}
		if value, set := vars["GIT_CONFIG_VALUE_"+n]; !set || value != "" {
			t.Errorf("GIT_CONFIG_VALUE_%s = %q (set: %v), want set and empty", n, value, set)
		}
		wantCount = strconv.Itoa(index + 1)
	} else if len(at) != 0 {
		t.Errorf("entries %q for %s, want none", at, key)
	}
	if got := vars["GIT_CONFIG_COUNT"]; got != wantCount {
		t.Errorf("GIT_CONFIG_COUNT = %q, want %q", got, wantCount)
	}
}

func TestGitProxyLogin_1979_SettingsGitGets(t *testing.T) {
	two := []string{
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=Fixture",
		"GIT_CONFIG_KEY_1=core.autocrlf", "GIT_CONFIG_VALUE_1=false",
	}
	for _, c := range []struct {
		name      string
		env       []string
		noLogin   bool
		index     int // where the entry for the proxy is wanted; -1 for none
		wantCount string
	}{
		{name: "no count", index: 0},
		{name: "empty count", env: []string{"GIT_CONFIG_COUNT="}, index: 0},
		{name: "count 2", env: two, index: 2},
		{name: "count with a leading space", env: append([]string{"GIT_CONFIG_COUNT= 2"}, two[1:]...), index: 2},
		{name: "unreadable count", env: []string{"GIT_CONFIG_COUNT=abc"}, index: -1, wantCount: "abc"},
		{name: "no proxy login", env: two, noLogin: true, index: -1, wantCount: "2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			proxy := cloneProxy1979(t)
			lim := sandbox.Limits{EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979}
			if c.noLogin {
				lim.EgressProxyToken = ""
			}
			home := t.TempDir()
			vars := loginVars1979(string(loginRun1979(t, home, loginEnv1979(home, c.env...), lim, "env").Stdout))
			wantProxyHelperSetting1979(t, vars, proxy.Addr(), c.index, c.wantCount)
			if c.index == 2 {
				for _, kv := range two[1:] {
					name, value, _ := strings.Cut(kv, "=")
					if vars[name] != value {
						t.Errorf("%s = %q, want the setting already there, %q", name, vars[name], value)
					}
				}
			}
		})
	}
}

// The sandbox's background spawn path, used for long-running children, gets the
// same setting, also after the settings of a connected login that arrive in the
// environment it is given.
func TestGitProxyLogin_1979_BackgroundSpawnGetsTheSetting(t *testing.T) {
	spawn := func(t *testing.T, extraEnv []string) (map[string]string, string) {
		t.Helper()
		proxy := cloneProxy1979(t)
		dir := t.TempDir()
		out := filepath.Join(dir, "environment")
		cmd, err := sandbox.SpawnBackgroundChild([]string{"sh", "-c", `env > "$1"`, "sh", out}, dir,
			loginEnv1979(dir, extraEnv...), 0,
			sandbox.Limits{WorkspaceDir: dir, EgressProxyAddr: proxy.Addr(), EgressProxyToken: cloneToken1979})
		if err != nil {
			t.Fatalf("sandbox.SpawnBackgroundChild: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("setup: the background child: %v", err)
		}
		return loginVars1979(loginFile1979(t, out)), proxy.Addr()
	}
	t.Run("no settings", func(t *testing.T) {
		vars, addr := spawn(t, nil)
		wantProxyHelperSetting1979(t, vars, addr, 0, "")
	})
	t.Run("connected login settings", func(t *testing.T) {
		set := loginConnected1979(t)
		login, count := loginSettings1979(t, set)
		vars, addr := spawn(t, set.Env)
		wantProxyHelperSetting1979(t, vars, addr, count, "")
		wantLoginSettingsKept1979(t, vars, login)
	})
}
