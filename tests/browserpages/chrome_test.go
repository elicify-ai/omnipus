package browserpages

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A missing Chrome skips on linux/arm64 alone, and only when none is installed.
func TestChrome_SkipsOnlyOnLinuxArm64WithoutOne(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		for _, goarch := range []string{"amd64", "arm64"} {
			for _, installed := range []bool{true, false} {
				want := goos+"/"+goarch == "linux/arm64" && !installed
				if got := skipWithoutChrome(goos, goarch, installed); got != want {
					t.Errorf("%s/%s, Chrome installed %v: skips %v, want %v", goos, goarch, installed, got, want)
				}
			}
		}
	}
}

// A Chrome that is there and does not start counts as installed: its tests
// fail and do not skip.
func TestChrome_InstalledIsAskedWithoutStartingIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in program is a shell script")
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		bin := t.TempDir()
		t.Setenv("PATH", bin)
		t.Setenv("HOME", t.TempDir())
		if chromeInstalled() {
			t.Fatal("empty machine: a Chrome is reported")
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if !chromeInstalled() {
			t.Errorf("%s is on the PATH and is not reported", name)
		}
		if usableChrome(filepath.Join(bin, name)) {
			t.Errorf("%s ends with an error and counts as usable", name)
		}
	}
}
