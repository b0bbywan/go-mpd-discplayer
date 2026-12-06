package cmd

import (
	"os"
	"testing"
)

// emptyDrive is a drive without disc in the tests: its TOC cannot be read.
const emptyDrive = "/dev/empty"

func TestMain(m *testing.M) {
	// Every other drive holds a 3 track disc
	readTrackCount = func(drive string) (int, error) {
		if drive == emptyDrive {
			return 0, errFake
		}
		return 3, nil
	}
	os.Exit(m.Run())
}
