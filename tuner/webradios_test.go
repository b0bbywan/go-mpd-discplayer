package tuner

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// newWebradioTestTuner is a tuner whose webradio playlist holds list.
func newWebradioTestTuner(t *testing.T, client *fakeClient, list ...webradios.Webradio) *Tuner {
	t.Helper()
	client.Folders.Playlists = t.TempDir()
	tu := newTestTuner(client, &fakeMounter{})
	if list != nil {
		if err := tu.player.WriteWebradios(list); err != nil {
			t.Fatal(err)
		}
	}
	tu.refreshWebradios()
	return tu
}

// assertWebradios checks the state and the playlist both hold want.
func assertWebradios(t *testing.T, tu *Tuner, want ...webradios.Webradio) {
	t.Helper()
	if want == nil {
		want = []webradios.Webradio{}
	}
	if got := tu.State().Webradios; !reflect.DeepEqual(got, want) {
		t.Errorf("state = %+v, want %+v", got, want)
	}
	if got, err := tu.player.ReadWebradios(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("playlist = %+v, %v, want %+v", got, err, want)
	}
}

var (
	radioA = webradios.Webradio{URL: "https://a.example/live", Name: "A", Genre: "Jazz"}
	radioB = webradios.Webradio{URL: "https://b.example/live", Name: "B"}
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
	if _, err := tu.AddWebradio(radioA); !errors.Is(err, webradios.ErrExists) {
		t.Errorf("AddWebradio() again: error = %v, want ErrExists", err)
	}

	renamed := radioA
	renamed.Name = "A2"
	if _, err := tu.UpdateWebradio(radioA.ID(), renamed); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, renamed, radioB)

	withLogo := renamed
	withLogo.Image = "https://a.example/logo"
	setLogo := func(w webradios.Webradio) (webradios.Webradio, error) { w.Image = withLogo.Image; return w, nil }
	if got, err := tu.PatchWebradio(renamed.ID(), setLogo); err != nil || !reflect.DeepEqual(got, withLogo) {
		t.Errorf("PatchWebradio() = %+v, %v, want %+v", got, err, withLogo)
	}
	assertWebradios(t, tu, withLogo, radioB)
	errRefused := errors.New("refused")
	refuse := func(w webradios.Webradio) (webradios.Webradio, error) { w.Name = "Refused"; return w, errRefused }
	if _, err := tu.PatchWebradio(renamed.ID(), refuse); !errors.Is(err, errRefused) {
		t.Errorf("PatchWebradio() refused: error = %v, want errRefused", err)
	}
	assertWebradios(t, tu, withLogo, radioB)
	if _, err := tu.PatchWebradio("nope", setLogo); !errors.Is(err, webradios.ErrUnknown) {
		t.Errorf("PatchWebradio() of an unknown id: error = %v, want ErrUnknown", err)
	}

	if err := tu.PlayWebradio(radioB.ID()); err != nil {
		t.Fatal(err)
	}
	assertCalls(t, client, "StartPlaylistEntry Webradios 1")

	if err := tu.RemoveWebradio(renamed.ID()); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, radioB)
	if err := tu.PlayWebradio(renamed.ID()); !errors.Is(err, webradios.ErrUnknown) {
		t.Errorf("PlayWebradio() of a webradio removed: error = %v, want ErrUnknown", err)
	}
	assertCalls(t, client, "StartPlaylistEntry Webradios 1")
}

// A change starts from the playlist, which another client may have changed.
func TestWebradiosChangedElsewhere(t *testing.T) {
	tu := newWebradioTestTuner(t, &fakeClient{}, radioA)
	if err := tu.player.WriteWebradios([]webradios.Webradio{radioA, radioB}); err != nil {
		t.Fatal(err)
	}
	if err := tu.RemoveWebradio(radioA.ID()); err != nil {
		t.Fatal(err)
	}
	assertWebradios(t, tu, radioB)
}

// A playlist that cannot be written is left as it was, and so is the state.
func TestWebradiosNotWritten(t *testing.T) {
	client := &fakeClient{}
	tu := newWebradioTestTuner(t, client, radioA)
	dir := client.Folders.Playlists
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
		if !errors.Is(err, webradios.ErrNoFolder) {
			t.Errorf("%s: error = %v, want ErrNoFolder", name, err)
		}
	}
	assertCalls(t, client)
}

// fakeDirectory finds a webradio named after the search.
type fakeDirectory struct{}

func (fakeDirectory) Search(_ context.Context, q webradios.Query) ([]webradios.Webradio, bool, error) {
	return []webradios.Webradio{{Name: q.Name}}, true, nil
}

func (fakeDirectory) FilterValues(_ context.Context, f webradios.Filter, q webradios.FilterQuery) ([]webradios.FilterValue, bool, error) {
	return []webradios.FilterValue{{Value: string(f), Name: q.Name}}, true, nil
}

func withDirectories(directories map[string]webradios.Directory) func(*player.Config) {
	return func(cfg *player.Config) { cfg.Directories = directories }
}

// reportedDirectory is told of the webradios played, and answers err.
type reportedDirectory struct {
	fakeDirectory
	played chan webradios.Webradio
	err    error
}

func (d reportedDirectory) ReportPlay(_ context.Context, w webradios.Webradio) error {
	d.played <- w
	return d.err
}

func TestReportPlay(t *testing.T) {
	found := webradios.Webradio{URL: "https://c.example/live", RadioBrowserUUID: "uuid"}
	tests := []struct {
		name string
		play func(*Tuner) error
		fail string // the MPD operation failing
		err  error  // the one of the report
		want []webradios.Webradio
	}{
		{"saved", func(tu *Tuner) error { return tu.PlayWebradio(radioB.ID()) }, "", nil, []webradios.Webradio{radioB}},
		{"not saved", func(tu *Tuner) error { return tu.PlayStream(found) }, "", nil, []webradios.Webradio{found}},
		{"report failing", func(tu *Tuner) error { return tu.PlayStream(found) }, "", errFake, []webradios.Webradio{found}},
		{"saved, not started", func(tu *Tuner) error { return tu.PlayWebradio(radioB.ID()) }, "StartPlaylistEntry", nil, nil},
		{"not saved, not started", func(tu *Tuner) error { return tu.PlayStream(found) }, "StartPlayback", nil, nil},
		{"resumed", (*Tuner).Play, "", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{Fail: map[string]bool{tt.fail: true}}
			client.Folders.Playlists = t.TempDir()
			directory := reportedDirectory{played: make(chan webradios.Webradio, 2), err: tt.err}
			// One that does not ask for the plays is left alone
			tu := newTestTuner(client, &fakeMounter{}, withDirectories(map[string]webradios.Directory{"reported": directory, "other": fakeDirectory{}}))
			if err := tu.player.WriteWebradios([]webradios.Webradio{radioA, radioB}); err != nil {
				t.Fatal(err)
			}
			if err := tt.play(tu); (err != nil) != (tt.fail != "") {
				t.Errorf("play error = %v, want one: %v", err, tt.fail != "")
			}
			tu.wg.Wait()
			close(directory.played)
			var got []webradios.Webradio
			for w := range directory.played {
				got = append(got, w)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("reported = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The state keeps the webradio played, which MPD only knows the URL of.
func TestPlayStreamState(t *testing.T) {
	client := &fakeClient{Fail: map[string]bool{}}
	tu := newTestTuner(client, &fakeMounter{})
	found := webradios.Webradio{URL: "https://c.example/live", Name: "C", Image: "https://c.example/logo.png"}
	sub := tu.Subscribe()
	defer sub.Close()
	if err := tu.PlayStream(found); err != nil {
		t.Fatal(err)
	}
	if got := tu.State().Stream; got == nil || !reflect.DeepEqual(*got, found) {
		t.Errorf("stream = %+v, want %+v", got, found)
	}
	if !sub.Take()[state.PlaybackChanged] {
		t.Error("no playback event for the webradio played")
	}

	// The previous one still plays
	client.Fail["StartPlayback"] = true
	if err := tu.PlayStream(radioA); err == nil {
		t.Fatal("PlayStream() error = nil")
	}
	if got := tu.State().Stream; got == nil || got.URL != found.URL {
		t.Errorf("stream = %+v after a failure, want %+v", got, found)
	}
}

func TestSearchWebradios(t *testing.T) {
	tu := newTestTuner(&fakeClient{}, &fakeMounter{}, withDirectories(map[string]webradios.Directory{"fake": fakeDirectory{}}))
	if got := tu.WebradioDirectories(); !reflect.DeepEqual(got, []string{"fake"}) {
		t.Errorf("WebradioDirectories() = %q", got)
	}
	found, more, err := tu.SearchWebradios(t.Context(), "fake", webradios.Query{Name: "FIP"})
	if err != nil || !more || len(found) != 1 || found[0].Name != "FIP" {
		t.Errorf("SearchWebradios() = %+v, %v, %v", found, more, err)
	}
	if _, _, err := tu.SearchWebradios(t.Context(), "other", webradios.Query{}); !errors.Is(err, webradios.ErrUnknownDirectory) {
		t.Errorf("SearchWebradios() of an unknown directory: error = %v, want ErrUnknownDirectory", err)
	}

	values, more, err := tu.WebradioFilterValues(t.Context(), "fake", webradios.FilterGenres, webradios.FilterQuery{Name: "jazz"})
	if want := []webradios.FilterValue{{Value: "genres", Name: "jazz"}}; err != nil || !more || !reflect.DeepEqual(values, want) {
		t.Errorf("WebradioFilterValues() = %+v, %v, %v, want %+v", values, more, err, want)
	}
	if _, _, err := tu.WebradioFilterValues(t.Context(), "other", webradios.FilterGenres, webradios.FilterQuery{}); !errors.Is(err, webradios.ErrUnknownDirectory) {
		t.Errorf("WebradioFilterValues() of an unknown directory: error = %v, want ErrUnknownDirectory", err)
	}
}
