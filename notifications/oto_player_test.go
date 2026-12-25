package notifications

import "testing"

// oto accepts a single context per process: no other test can create an OtoPlayer.
func TestNewOtoPlayerFailsWithoutAudio(t *testing.T) {
	t.Setenv("PULSE_SERVER", "/nonexistent")
	t.Setenv("ALSA_CONFIG_PATH", "/nonexistent")

	if _, err := NewOtoPlayer(&SoundCache{}); err == nil {
		t.Fatal("no error without any audio output")
	}
}
