//go:build linux || darwin

package browser

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// TestManagedChrome_IsReachedOnlyThroughItsPipe proves that a Chrome started
// here opens no TCP port that another process could drive it through, and that
// a browser configured by address is still dialed at exactly that address while
// the other one is running.
func TestManagedChrome_IsReachedOnlyThroughItsPipe(t *testing.T) {
	skipIfNoBrowser(t)

	// The check has to be able to see an open port: this process opens one.
	control, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer control.Close()
	_, controlPort, err := net.SplitHostPort(control.Addr().String())
	require.NoError(t, err)
	require.Contains(t, listeningPorts(t, syscall.Getpgrp()), controlPort)

	cfg, home := newCoordinatorTestConfig(t)
	coord := NewBrowserCoordinator(home, cfg)
	t.Cleanup(coord.Shutdown)
	mgr := newTestManager(t, cfg)
	mgr.AttachSharedChrome(coord, browserTestKey("agent-a"))
	root, err := coord.Register(context.Background(), "agent-a", mgr)
	require.NoError(t, err)
	pid := coord.PID()
	require.NotZero(t, pid)
	group, err := syscall.Getpgid(pid)
	require.NoError(t, err)
	require.NotEqual(t, syscall.Getpgrp(), group, "Chrome must run in its own process group")

	tab, closeTab := chromedp.NewContext(root)
	defer closeTab()
	require.NoError(t, chromedp.Do(tab, chromedp.Navigate("about:blank")))
	require.Empty(t, listeningPorts(t, group), "Chrome listens on a TCP port")

	var asked atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.Host + r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	address := strings.TrimPrefix(server.URL, "http://") + "/devtools/browser/configured"
	configured, closeConfigured := newRemoteBrowserContext(context.Background(), "ws://"+address)
	defer closeConfigured()
	remote, closeRemote := chromedp.NewContext(configured)
	defer closeRemote()
	require.Error(t, chromedp.Do(remote), "the server is no browser, so connecting must fail")
	require.Equal(t, address, asked.Load())
}

// listeningPorts returns the TCP ports that the processes of the group listen on.
func listeningPorts(t *testing.T, group int) []string {
	t.Helper()
	if runtime.GOOS == "linux" {
		return listeningPortsProc(t, group)
	}
	// lsof exits with 1 both when nothing matches and on a real error, and
	// prints a message only for the error.
	var out, problems bytes.Buffer
	cmd := exec.Command("lsof", "-nP", "-a", "-iTCP", "-sTCP:LISTEN", "-Fn", "-g", strconv.Itoa(group))
	cmd.Stdout, cmd.Stderr = &out, &problems
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		require.ErrorAs(t, err, &exit)
		require.Empty(t, problems.String())
	}
	var ports []string
	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "n") {
			ports = append(ports, line[strings.LastIndex(line, ":")+1:])
		}
	}
	return ports
}

func listeningPortsProc(t *testing.T, group int) []string {
	t.Helper()
	const stateListen = "0A"
	portOf := map[string]string{} // socket inode → port
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(table)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, err)
		for _, line := range strings.Split(string(data), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != stateListen {
				continue
			}
			port, err := strconv.ParseUint(f[1][strings.LastIndex(f[1], ":")+1:], 16, 16)
			require.NoError(t, err)
			portOf["socket:["+f[9]+"]"] = strconv.FormatUint(port, 10)
		}
	}
	dirs, err := filepath.Glob("/proc/[0-9]*")
	require.NoError(t, err)
	var ports []string
	for _, dir := range dirs {
		pid, err := strconv.Atoi(filepath.Base(dir))
		require.NoError(t, err)
		if g, err := syscall.Getpgid(pid); err != nil || g != group {
			continue // another group, or gone since the listing
		}
		files, _ := filepath.Glob(dir + "/fd/*")
		for _, file := range files {
			if link, err := os.Readlink(file); err == nil && portOf[link] != "" {
				ports = append(ports, portOf[link])
			}
		}
	}
	return ports
}
