package cmd

import (
	"os"
	"testing"
)

// emptyDrive is a drive without disc in the tests: its TOC cannot be read.
const emptyDrive = "/dev/empty"

func TestMain(m *testing.M) {
	// The Tuner keeps its disc file in the runtime directory: never the real one
	dir, err := os.MkdirTemp("", "discplayer-runtime")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("XDG_RUNTIME_DIR", dir); err != nil {
		panic(err)
	}
	// Every other drive holds a 3 track disc
	readTrackCount = func(drive string) (int, error) {
		if drive == emptyDrive {
			return 0, errFake
		}
		return 3, nil
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
