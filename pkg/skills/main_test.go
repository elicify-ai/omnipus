package skills

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "omnipus-test-")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("OMNIPUS_HOME", home); err != nil {
		os.RemoveAll(home)
		panic(err)
	}
	code := m.Run()
	if err := os.RemoveAll(home); err != nil {
		panic(err)
	}
	os.Exit(code)
}
