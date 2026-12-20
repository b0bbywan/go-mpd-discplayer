package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// newWebradioTestTuner is a tuner whose webradio playlist holds list.
func newWebradioTestTuner(t *testing.T, client *fakeClient, list ...state.Webradio) *Tuner {
	t.Helper()
	tu := newTestTuner(client, &fakeMounter{})
	tu.player.Webradios = state.NewWebradioFile(t.TempDir())
	if list != nil {
		if err := tu.player.Webradios.Write(list); err != nil {
			t.Fatal(err)
		}
	}
	tu.refreshWebradios()
	return tu
}

// assertWebradios checks the state and the playlist both hold want.
func assertWebradios(t *testing.T, tu *Tuner, want ...state.Webradio) {
	t.Helper()
	if want == nil {
		want = []state.Webradio{}
	}
	if got := tu.State().Webradios; !reflect.DeepEqual(got, want) {
		t.Errorf("state = %+v, want %+v", got, want)
	}
	if got, err := tu.player.Webradios.Read(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("playlist = %+v, %v, want %+v", got, err, want)
	}
}

var (
	radioA = state.Webradio{URL: "https://a.example/live", Name: "A", Genre: "Jazz"}
	radioB = state.Webradio{URL: "https://b.example/live", Name: "B"}
)

func TestWebradios(t *testing.T) {
	client := &fakeClient{}
	tu := newWebradioTestTuner(t, client)
	assertWebradios(t, tu)

	if _, err := tu.AddWebradio(radioA); err != nil {
		t.Fatal(err)
	}
	if _, err := tu.AddWebradio(radioB); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, radioA, radioB)
	if _, err := tu.AddWebradio(radioA); !errors.Is(err, state.ErrWebradioExists) {
		t.Errorf("AddWebradio() again: error = %v, want ErrWebradioExists", err)
	}

	renamed := radioA
	renamed.Name = "A2"
	if _, err := tu.UpdateWebradio(radioA.ID(), renamed); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, renamed, radioB)

	withLogo := renamed
	withLogo.Image = "https://a.example/logo"
	setLogo := func(w state.Webradio) (state.Webradio, error) { w.Image = withLogo.Image; return w, nil }
	if got, err := tu.PatchWebradio(renamed.ID(), setLogo); err != nil || !reflect.DeepEqual(got, withLogo) {
		t.Errorf("PatchWebradio() = %+v, %v, want %+v", got, err, withLogo)
	}
	assertWebradios(t, tu, withLogo, radioB)
	errRefused := errors.New("refused")
	refuse := func(w state.Webradio) (state.Webradio, error) { w.Name = "Refused"; return w, errRefused }
	if _, err := tu.PatchWebradio(renamed.ID(), refuse); !errors.Is(err, errRefused) {
		t.Errorf("PatchWebradio() refused: error = %v, want errRefused", err)
	}
	assertWebradios(t, tu, withLogo, radioB)
	if _, err := tu.PatchWebradio("nope", setLogo); !errors.Is(err, state.ErrUnknownWebradio) {
		t.Errorf("PatchWebradio() of an unknown id: error = %v, want ErrUnknownWebradio", err)
	}

	if err := tu.PlayWebradio(radioB.ID()); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, client, "StartPlaylistEntry Webradios 1")

	if err := tu.RemoveWebradio(renamed.ID()); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, radioB)
	if err := tu.PlayWebradio(renamed.ID()); !errors.Is(err, state.ErrUnknownWebradio) {
		t.Errorf("PlayWebradio() of a webradio removed: error = %v, want ErrUnknownWebradio", err)
	}
	assertCalls(t, client, "StartPlaylistEntry Webradios 1")
}

// A change starts from the playlist, which another client may have changed.
func TestWebradiosChangedElsewhere(t *testing.T) {
	tu := newWebradioTestTuner(t, &fakeClient{}, radioA)
	if err := tu.player.Webradios.Write([]state.Webradio{radioA, radioB}); err != nil {
		t.Fatal(err)
	}
	if err := tu.RemoveWebradio(radioA.ID()); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, radioB)
}

// A playlist that cannot be written is left as it was, and so is the state.
func TestWebradiosNotWritten(t *testing.T) {
	tu := newWebradioTestTuner(t, &fakeClient{}, radioA)
	dir := filepath.Dir(string(tu.player.Webradios))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := tu.AddWebradio(radioB); err == nil {
		t.Fatal("AddWebradio() error = nil in a read-only folder")
	}
	assertWebradios(t, tu, radioA)
}

func TestWebradiosUnavailable(t *testing.T) {
	client := &fakeClient{}
	tu := newTestTuner(client, &fakeMounter{})
	tu.refreshWebradios()
	if tu.State().Webradios != nil {
		t.Errorf("webradios = %v without a playlist folder, want nil", tu.State().Webradios)
	}
	for name, err := range map[string]error{
		"add":  func() error { _, err := tu.AddWebradio(radioA); return err }(),
		"play": tu.PlayWebradio(radioA.ID()),
	} {
		if !errors.Is(err, state.ErrNoWebradios) {
			t.Errorf("%s: error = %v, want ErrNoWebradios", name, err)
		}
	}
	assertCalls(t, client)
}
