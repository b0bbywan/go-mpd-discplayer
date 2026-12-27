package ui

import (
	"bufio"
	"cmp"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

type fakeTuner struct {
	state.Store
	directories []string
	// found, values, more and err are what the search returns
	found  []webradios.Webradio
	values []webradios.FilterValue
	more   bool
	err    error
	// directory and query are the ones of the last search
	directory string
	query     webradios.Query
	// valuesErr fails the values only, asked valuesCalls times
	valuesErr   error
	valuesCalls int
}

func (f *fakeTuner) State() state.State { return f.Load() }

func (f *fakeTuner) WebradioDirectories() []string { return f.directories }

func (f *fakeTuner) SearchWebradios(_ context.Context, directory string, q webradios.Query) ([]webradios.Webradio, bool, error) {
	f.directory, f.query = directory, q
	return f.found, f.more, f.err
}

func (f *fakeTuner) WebradioFilterValues(context.Context, string, webradios.Filter, webradios.FilterQuery) ([]webradios.FilterValue, bool, error) {
	f.valuesCalls++
	return f.values, f.more, cmp.Or(f.err, f.valuesErr)
}

func newTestHandler(tuner Tuner) http.Handler {
	mux := http.NewServeMux()
	New(tuner).RegisterRoutes(mux)
	return mux
}

func get(t *testing.T, h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestPage(t *testing.T) {
	tuner := &fakeTuner{}
	tuner.SetPlayback(&mpdplayer.Playback{
		State: "play", Source: mpdplayer.SourceMount, Mount: "MY KEY", File: "MY KEY/a.flac",
		Title: "<script>alert(1)</script>", Position: 1, Length: 2,
	})
	tuner.SetMounts([]mpdplayer.Mount{{Name: "MY KEY"}, {Name: "a/b?"}})
	tuner.SetDisc(&state.Disc{Device: "/dev/sr0", Status: state.Ready, Album: "The Album"})

	rec := get(t, newTestHandler(tuner), httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<base href="/">`,
		`&lt;script&gt;alert(1)`, // the tags of a song are not trusted
		`hx-post="player/pause"`,
		`hx-post="player/mounts/MY%20KEY/eject"`,
		`hx-post="player/mounts/a%2Fb%3F/play"`,
		"The Album",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the page:\n%s", want, body)
		}
	}
}

// The page shows the list and the form of the webradios saved once their playlist
// is known, else a form to play a stream only. It holds both, for ui.js to swap
// them when the playlist is known later.
func TestPageStreamForm(t *testing.T) {
	tuner := &fakeTuner{}
	h := newTestHandler(tuner)
	for _, known := range []bool{false, true} {
		want := []string{"false"}
		if known {
			tuner.SetWebradios([]webradios.Webradio{})
			want = []string{"true", "true"} // the list and its form
		}
		body := get(t, h, httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
		if got := shownStates(body, "playlist"); !slices.Equal(got, want) {
			t.Errorf("playlist known %t: shown = %q, want %q", known, got, want)
		}
		if got := strings.Contains(body, `id="saved-list"`); got != known {
			t.Errorf("playlist known %t: list of the webradios in the page = %t", known, got)
		}
		for _, want := range []string{`hx-post="player/stream/play"`, `hx-post="player/webradios"`, `sse-swap="webradios"`} {
			if !strings.Contains(body, want) {
				t.Errorf("playlist known %t: no %q in the page", known, want)
			}
		}
	}
}

// The edit button of a webradio gives the form its logo, to keep or change.
func TestPageWebradioEditImage(t *testing.T) {
	tuner := &fakeTuner{}
	tuner.SetWebradios([]webradios.Webradio{{URL: "https://radio.example/fip", Name: "FIP", Image: "https://radio.example/fip.png"}})
	body := get(t, newTestHandler(tuner), httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
	if !strings.Contains(body, `data-image="https://radio.example/fip.png"`) {
		t.Errorf("no logo on the edit button:\n%s", body)
	}
}

// The edit button has the same id whether its webradio is playing or not.
// Without one, the update of the page makes it out of the play button that goes
// away, whose htmx listener stays: editing would play the webradio again.
func TestPageWebradioEditID(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP"}
	tuner := &fakeTuner{}
	tuner.SetWebradios([]webradios.Webradio{fip})
	h := newTestHandler(tuner)
	for _, state := range []string{"stop", "play"} {
		tuner.SetPlayback(&mpdplayer.Playback{State: state, Source: mpdplayer.SourceStream, URL: fip.URL, Length: 1})
		body := get(t, h, httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
		if !strings.Contains(body, `id="edit-`+fip.ID()+`"`) {
			t.Errorf("%s: no id on the edit button:\n%s", state, body)
		}
	}
}

func TestBasePath(t *testing.T) {
	unix, tcp := &net.UnixAddr{Net: "unix"}, &net.TCPAddr{}
	tests := []struct {
		name, prefix string
		addr         net.Addr
		want         string
	}{
		{"proxied", "/odio/discplayer", unix, "/odio/discplayer/"},
		{"trailing slash", "/odio/", unix, "/odio/"},
		{"no prefix", "", unix, "/"},
		{"another host", "//evil.example", unix, "/evil.example/"},
		{"URL", "https://evil.example/", unix, "/"},
		// Anyone on the network can send it there
		{"TCP", "/odio", tcp, "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, tt.addr))
			r.Header.Set("X-Forwarded-Prefix", tt.prefix)
			if got := basePath(r); got != tt.want {
				t.Errorf("basePath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStatic(t *testing.T) {
	h := newTestHandler(&fakeTuner{})
	r := httptest.NewRequest(http.MethodGet, "/static/ui.js", nil)
	rec := get(t, h, r)
	etag := rec.Header().Get("ETag")
	if rec.Code != http.StatusOK || etag == "" {
		t.Fatalf("status = %d, ETag = %q", rec.Code, etag)
	}
	r.Header.Set("If-None-Match", etag)
	if rec := get(t, h, r); rec.Code != http.StatusNotModified {
		t.Errorf("status = %d with its ETag, want %d", rec.Code, http.StatusNotModified)
	}
	for _, path := range []string{"/static/nope.js", "/static/", "/static/..%2Fui.go"} {
		if rec := get(t, h, httptest.NewRequest(http.MethodGet, path, nil)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, http.StatusNotFound)
		}
	}
}

// The files the page names are all served.
func TestPageFiles(t *testing.T) {
	h := newTestHandler(&fakeTuner{})
	body := get(t, h, httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
	files := 0
	for _, part := range strings.Split(body, `"static/`)[1:] {
		name, _, _ := strings.Cut(part, `"`)
		files++
		if rec := get(t, h, httptest.NewRequest(http.MethodGet, "/static/"+name, nil)); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d", name, rec.Code)
		}
	}
	if files == 0 {
		t.Error("no file in the page")
	}
}

func TestEvents(t *testing.T) {
	tuner := &fakeTuner{}
	srv := httptest.NewServer(newTestHandler(tuner))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q", got)
	}

	// Reads n messages, checking each line is a field
	lines := bufio.NewScanner(resp.Body)
	data := ""
	read := func(n int) []string {
		var names []string
		for data = ""; n > 0; {
			if !lines.Scan() {
				t.Fatalf("stream ended: %v", lines.Err())
			}
			line := lines.Text()
			name, isEvent := strings.CutPrefix(line, "event: ")
			switch {
			case isEvent:
				names = append(names, name)
			case line == "":
				n--
			case strings.HasPrefix(line, "data: "):
				data += line
			default:
				t.Errorf("line outside of a field: %q", line)
			}
		}
		return names
	}
	check := func(change string, want ...string) {
		t.Helper()
		if got := read(len(want)); !slices.Equal(got, want) {
			t.Errorf("sections sent %s = %v, want %v", change, got, want)
		}
	}

	check("on connection", "player", "disc", "mounts", "webradios")
	tuner.SetDisc(&state.Disc{Device: "/dev/sr0"})
	check("for the disc", "player", "disc")
	tuner.SetWebradios([]webradios.Webradio{{URL: "https://radio.example/", Name: "My radio"}})
	check("for the webradios", "player", "webradios")
	tuner.SetPlayback(&mpdplayer.Playback{State: "stop"})
	check("for the playback", "player", "disc", "mounts", "webradios")
	tuner.SetMounts([]mpdplayer.Mount{{Name: "MUSIC"}})
	check("for the mounts", "mounts")
	if !strings.Contains(data, "MUSIC") {
		t.Error("the mounts sent are not the ones of the state")
	}
}

// EventSource ends a line at "\r" too: none may start outside of a field.
func TestWriteEvent(t *testing.T) {
	var b strings.Builder
	if err := writeEvent(&b, "disc", "\n<p>a\r\nb\rc\nd</p>\n"); err != nil {
		t.Fatal(err)
	}
	want := "event: disc\ndata: <p>a\ndata: b\ndata: c\ndata: d</p>\n\n"
	if b.String() != want {
		t.Errorf("event = %q, want %q", b.String(), want)
	}
}

func playerPage(t *testing.T, pb *mpdplayer.Playback) string {
	t.Helper()
	tuner := &fakeTuner{}
	tuner.SetPlayback(pb)
	return get(t, newTestHandler(tuner), httptest.NewRequest(http.MethodGet, "/", nil)).Body.String()
}

// The name of a USB storage is cut, not the column of the player stretched.
func TestPlayerMountName(t *testing.T) {
	body := playerPage(t, &mpdplayer.Playback{State: "play", Source: mpdplayer.SourceMount, Mount: "SANDISK_ULTRA_64GB", File: "SANDISK_ULTRA_64GB/a.flac"})
	if !strings.Contains(body, `<span class="name">SANDISK_ULTRA_64GB</span>`) {
		t.Errorf("the mount name is not in a span of its own:\n%s", body)
	}
}

// A cover zooms, from a button; an icon in its place does not.
func TestPlayerCoverZoom(t *testing.T) {
	body := playerPage(t, &mpdplayer.Playback{State: "play", Source: mpdplayer.SourceMount, Mount: "KEY", File: "KEY/a.flac"})
	for _, want := range []string{`<button type="button" class="cover" aria-label="Zoom the cover" title="Zoom the cover" disabled>`, `<dialog id="cover-zoom"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the page with a cover", want)
		}
	}
	body = playerPage(t, &mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream, URL: "https://radio.example/fip"})
	if !strings.Contains(body, `<div class="cover">`) || strings.Contains(body, `<button type="button" class="cover"`) {
		t.Errorf("not a plain cover without a picture:\n%s", body)
	}
}
