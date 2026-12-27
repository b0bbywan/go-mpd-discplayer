package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

type fakeTuner struct {
	calls []string
	err   error
	state state.State
	// coverPath and coverErr are what DiscCover returns
	coverPath string
	coverErr  error
	// songCover and songCoverErr are what SongCover returns
	songCover    []byte
	songCoverErr error
	// found and more are what SearchWebradios returns, values and more what
	// WebradioFilterValues does
	found  []webradios.Webradio
	values []webradios.FilterValue
	more   bool
}

func (f *fakeTuner) WebradioFilterValues(_ context.Context, directory string, filter webradios.Filter, q webradios.FilterQuery) ([]webradios.FilterValue, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("webradio_filter_values %s %s %+v", directory, filter, q))
	return f.values, f.more, f.err
}

func (f *fakeTuner) SearchWebradios(_ context.Context, directory string, q webradios.Query) ([]webradios.Webradio, bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("search_webradios %s %+v", directory, q))
	return f.found, f.more, f.err
}

func (f *fakeTuner) SongCover(uri string) ([]byte, error) {
	f.calls = append(f.calls, "song_cover "+uri)
	return f.songCover, f.songCoverErr
}

func (f *fakeTuner) DiscCover(id string) (string, error) {
	f.calls = append(f.calls, "disc_cover "+id)
	return f.coverPath, f.coverErr
}

func (f *fakeTuner) State() state.State {
	f.calls = append(f.calls, "state")
	return f.state
}

func (f *fakeTuner) AddWebradio(w webradios.Webradio) (webradios.Webradio, error) {
	f.calls = append(f.calls, "add_webradio "+w.Name+" "+w.URL)
	return w, f.err
}

func (f *fakeTuner) UpdateWebradio(id string, w webradios.Webradio) (webradios.Webradio, error) {
	f.calls = append(f.calls, "update_webradio "+id+" "+w.Name+" "+w.URL)
	return w, f.err
}

// PatchWebradio applies apply to a webradio named FIP.
func (f *fakeTuner) PatchWebradio(id string, apply func(webradios.Webradio) (webradios.Webradio, error)) (webradios.Webradio, error) {
	f.calls = append(f.calls, "patch_webradio "+id)
	w, err := apply(webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP"})
	if err != nil {
		return w, err
	}
	return w, f.err
}

func (f *fakeTuner) RemoveWebradio(id string) error {
	f.calls = append(f.calls, "remove_webradio "+id)
	return f.err
}

func (f *fakeTuner) PlayWebradio(id string) error {
	f.calls = append(f.calls, "play_webradio "+id)
	return f.err
}

func (f *fakeTuner) PlayMount(name string) error {
	f.calls = append(f.calls, "play_mount "+name)
	return f.err
}

func (f *fakeTuner) StopMount(name string) error {
	f.calls = append(f.calls, "stop_mount "+name)
	return f.err
}

func (f *fakeTuner) ClearMount(name string) error {
	f.calls = append(f.calls, "clear_mount "+name)
	return f.err
}

func (f *fakeTuner) EjectMount(name string) error {
	f.calls = append(f.calls, "eject_mount "+name)
	return f.err
}

func (f *fakeTuner) PlayDisc(drive string) error {
	f.calls = append(f.calls, "play_disc")
	return f.err
}

func (f *fakeTuner) PlayStream(w webradios.Webradio) error {
	f.calls = append(f.calls, strings.TrimSpace("play_stream "+w.URL+" "+w.RadioBrowserUUID))
	return f.err
}

func (f *fakeTuner) Play() error {
	f.calls = append(f.calls, "play")
	return f.err
}

func (f *fakeTuner) Pause() error {
	f.calls = append(f.calls, "pause")
	return f.err
}

func (f *fakeTuner) Next() error {
	f.calls = append(f.calls, "next")
	return f.err
}

func (f *fakeTuner) Previous() error {
	f.calls = append(f.calls, "previous")
	return f.err
}

func (f *fakeTuner) Stop() error {
	f.calls = append(f.calls, "stop")
	return f.err
}

func (f *fakeTuner) StopDisc() error {
	f.calls = append(f.calls, "stop_disc")
	return f.err
}

func (f *fakeTuner) ClearDisc() error {
	f.calls = append(f.calls, "clear_disc")
	return f.err
}

func (f *fakeTuner) EjectDisc(drive string) error {
	f.calls = append(f.calls, "eject")
	return f.err
}

func serve(t *testing.T, tuner Tuner, method, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	return serveBody(t, tuner, method, path, header, "")
}

func serveBody(t *testing.T, tuner Tuner, method, path string, header http.Header, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	NewServer(Config{}, tuner).Handler().ServeHTTP(rec, req)
	return rec
}

func TestPlayerRoutes(t *testing.T) {
	tests := []struct {
		path string
		call string
	}{
		{"/player/play", "play"},
		{"/player/pause", "pause"},
		{"/player/next", "next"},
		{"/player/previous", "previous"},
		{"/player/stop", "stop"},
		{"/player/disc/play", "play_disc"},
		{"/player/disc/stop", "stop_disc"},
		{"/player/disc/clear", "clear_disc"},
		{"/player/disc/eject", "eject"},
		{"/player/mounts/MYUSB/play", "play_mount MYUSB"},
		{"/player/mounts/MYUSB/stop", "stop_mount MYUSB"},
		{"/player/mounts/MYUSB/clear", "clear_mount MYUSB"},
		{"/player/mounts/MYUSB/eject", "eject_mount MYUSB"},
		{"/player/mounts/MY%20USB/play", "play_mount MY USB"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			tuner := &fakeTuner{}
			rec := serve(t, tuner, http.MethodPost, tt.path, nil)
			if rec.Code != http.StatusAccepted {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusAccepted)
			}
			if len(tuner.calls) != 1 || tuner.calls[0] != tt.call {
				t.Errorf("calls = %v, want [%s]", tuner.calls, tt.call)
			}
		})
	}
}

func TestStream(t *testing.T) {
	jsonType := http.Header{"Content-Type": {"application/json"}}
	tests := []struct {
		name   string
		header http.Header
		body   string
		code   int
	}{
		{"webradio", jsonType, `{"url": "https://stream.example.com/radio.mp3"}`, http.StatusAccepted},
		{"json with charset", http.Header{"Content-Type": {"application/json; charset=utf-8"}}, `{"url": "https://stream.example.com/radio.mp3"}`, http.StatusAccepted},
		{"no content type", nil, `{"url": "https://stream.example.com/radio.mp3"}`, http.StatusUnsupportedMediaType},
		{"other content type", http.Header{"Content-Type": {"text/plain"}}, `{"url": "https://stream.example.com/radio.mp3"}`, http.StatusUnsupportedMediaType},
		{"invalid json", jsonType, `{"url":`, http.StatusBadRequest},
		{"missing url", jsonType, `{}`, http.StatusBadRequest},
		{"local file", jsonType, `{"url": "file:///etc/passwd"}`, http.StatusBadRequest},
		{"relative path", jsonType, `{"url": "Music/album"}`, http.StatusBadRequest},
		{"too large", jsonType, `{"url": "https://` + strings.Repeat("a", maxRequestBodySize) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tuner := &fakeTuner{}
			rec := serveBody(t, tuner, http.MethodPost, "/player/stream/play", tt.header, tt.body)
			if rec.Code != tt.code {
				t.Errorf("status = %d, want %d (%s)", rec.Code, tt.code, rec.Body.String())
			}
			wantCalls := 0
			if tt.code == http.StatusAccepted {
				wantCalls = 1
			}
			if len(tuner.calls) != wantCalls {
				t.Errorf("calls = %v, want %d", tuner.calls, wantCalls)
			}
		})
	}
}

func TestStreamPassesURL(t *testing.T) {
	tuner := &fakeTuner{}
	serveBody(t, tuner, http.MethodPost, "/player/stream/play",
		http.Header{"Content-Type": {"application/json"}}, `{"url": "http://radio.example.com:8000/live"}`)
	if len(tuner.calls) != 1 || tuner.calls[0] != "play_stream http://radio.example.com:8000/live" {
		t.Errorf("calls = %v", tuner.calls)
	}
}

// The fields other than the URL are optional, and not checked.
func TestStreamPassesWebradio(t *testing.T) {
	tuner := &fakeTuner{}
	rec := serveBody(t, tuner, http.MethodPost, "/player/stream/play", http.Header{"Content-Type": {"application/json"}},
		`{"url": "http://radio.example/", "image": "not a URL", "genre": null, "radiobrowser_uuid": "uuid"}`)
	if rec.Code != http.StatusAccepted || !reflect.DeepEqual(tuner.calls, []string{"play_stream http://radio.example/ uuid"}) {
		t.Errorf("status = %d, calls = %v", rec.Code, tuner.calls)
	}
}

func TestPlayerRouteError(t *testing.T) {
	tuner := &fakeTuner{err: errors.New("no disc")}
	rec := serve(t, tuner, http.MethodPost, "/player/disc/eject", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if body := rec.Body.String(); body != "no disc\n" {
		t.Errorf("body = %q, want %q", body, "no disc\n")
	}
}

func TestPlayerRouteNoDisc(t *testing.T) {
	for _, err := range []error{detect.ErrNoDisc, detect.ErrSeveralDiscs, detect.ErrNoDrive, detect.ErrSeveralDrives} {
		tuner := &fakeTuner{err: fmt.Errorf("looking for a disc: %w", err)}
		if rec := serve(t, tuner, http.MethodPost, "/player/disc/eject", nil); rec.Code != http.StatusConflict {
			t.Errorf("%v: status = %d, want %d", err, rec.Code, http.StatusConflict)
		}
	}
}

func TestPlayerRouteMPDError(t *testing.T) {
	tuner := &fakeTuner{err: fmt.Errorf("error stopping playback: %w", mpdplayer.ErrMPD)}
	if rec := serve(t, tuner, http.MethodPost, "/player/stop", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
}

func TestPlayerRouteUnknownMount(t *testing.T) {
	tuner := &fakeTuner{err: fmt.Errorf("NAS: %w", mpdplayer.ErrUnknownMount)}
	if rec := serve(t, tuner, http.MethodPost, "/player/mounts/NAS/play", nil); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestMounts(t *testing.T) {
	tests := []struct {
		name   string
		mounts []mpdplayer.Mount
		want   string
	}{
		{"mounts", []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://a"}},
			`[{"name":"MYUSB","storage":"udisks://a"}]` + "\n"},
		{"none", nil, "[]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := state.State{Mounts: tt.mounts, Playback: &mpdplayer.Playback{}}
			rec := serve(t, &fakeTuner{state: st}, http.MethodGet, "/player/mounts", nil)
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := rec.Body.String(); got != tt.want {
				t.Errorf("body = %q, want %q", got, tt.want)
			}
		})
	}
}

func ptr(f float64) *float64 { return &f }

func TestStatus(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MUSIC", Storage: "udisks://by-uuid-3A4F-1C2B"}}
	// Read on a +01:00 clock, reported in UTC
	at := time.Date(2026, 12, 6, 22, 4, 5, 123456789, time.FixedZone("CET", 3600))
	const noDisc = `"disc":null,`
	mountCover := songCoverVersion(mpdplayer.Playback{Source: mpdplayer.SourceMount, File: "MUSIC/a.flac", Modified: "2026-12-06T20:00:00Z"})
	tests := []struct {
		name  string
		state state.State
		want  string
	}{
		{"disc", state.State{Mounts: usb, Playback: &mpdplayer.Playback{
			At: at, State: "play", Source: mpdplayer.SourceDisc,
			Title: "Bruxelles", Artist: "Benabar", Album: "Reprise des negociations",
			Position: 2, Length: 2, Elapsed: ptr(102.3), Duration: ptr(224),
		}, Disc: &state.Disc{
			ID: "9c0bf40c", Device: "/dev/sr0", Status: state.Ready,
			Album: "Reprise des negociations", Artist: "Benabar", Date: "2005", Genre: "Chanson",
			Tracks: []string{"Le diner", "Bruxelles"},
		}}, `{"playback":{"at":"2026-12-06T21:04:05.123Z","state":"play","source":"disc","mount":null,"title":"Bruxelles","artist":"Benabar",` +
			`"album":"Reprise des negociations","name":null,"url":null,"position":2,"length":2,"elapsed":102.3,"duration":224,"cover":null},` +
			`"disc":{"id":"9c0bf40c","device":"/dev/sr0","status":"ready","album":"Reprise des negociations","artist":"Benabar",` +
			`"date":"2005","genre":"Chanson","tracks":["Le diner","Bruxelles"],"cover":null},` +
			`"mounts":[{"name":"MUSIC","storage":"udisks://by-uuid-3A4F-1C2B"}]}`},
		{"disc resolving", state.State{Playback: &mpdplayer.Playback{At: at, State: "stop"},
			Disc: &state.Disc{Device: "/dev/sr0", Status: state.Resolving}},
			`{"playback":{"at":"2026-12-06T21:04:05.123Z","state":"stop","source":null,"mount":null,"title":null,"artist":null,` +
				`"album":null,"name":null,"url":null,"position":null,"length":0,"elapsed":null,"duration":null,"cover":null},` +
				`"disc":{"id":null,"device":"/dev/sr0","status":"resolving","album":null,"artist":null,` +
				`"date":null,"genre":null,"tracks":null,"cover":null},"mounts":[]}`},
		{"mount", state.State{Mounts: usb, Playback: &mpdplayer.Playback{
			At: at, State: "pause", Source: mpdplayer.SourceMount, Mount: "MUSIC",
			File: "MUSIC/a.flac", Modified: "2026-12-06T20:00:00Z", Position: 1, Length: 1, Elapsed: ptr(0), Duration: ptr(60),
		}}, `{"playback":{"at":"2026-12-06T21:04:05.123Z","state":"pause","source":"mount","mount":"MUSIC","title":null,"artist":null,` +
			`"album":null,"name":null,"url":null,"position":1,"length":1,"elapsed":0,"duration":60,"cover":"player/cover?v=` + mountCover + `"},` + noDisc +
			`"mounts":[{"name":"MUSIC","storage":"udisks://by-uuid-3A4F-1C2B"}]}`},
		{"stream", state.State{Playback: &mpdplayer.Playback{
			At: at, State: "play", Source: mpdplayer.SourceStream, URL: "https://radio.example/live",
			Title: "Live", Name: "Radio", Position: 1, Length: 1, Elapsed: ptr(12),
		}}, `{"playback":{"at":"2026-12-06T21:04:05.123Z","state":"play","source":"stream","mount":null,"title":"Live","artist":null,` +
			`"album":null,"name":"Radio","url":"https://radio.example/live","position":1,"length":1,"elapsed":12,"duration":null,"cover":null},` + noDisc +
			`"mounts":[]}`},
		{"stopped", state.State{Playback: &mpdplayer.Playback{At: at, State: "stop"}},
			`{"playback":{"at":"2026-12-06T21:04:05.123Z","state":"stop","source":null,"mount":null,"title":null,"artist":null,` +
				`"album":null,"name":null,"url":null,"position":null,"length":0,"elapsed":null,"duration":null,"cover":null},` + noDisc +
				`"mounts":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, &fakeTuner{state: tt.state}, http.MethodGet, "/player/status", nil)
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
			if got := rec.Body.String(); got != tt.want+"\n" {
				t.Errorf("body = %s\nwant   %s", got, tt.want)
			}
		})
	}
}

func TestStatusCoverURL(t *testing.T) {
	modTime := time.Date(2026, 10, 24, 17, 46, 2, 345e6, time.UTC)
	tests := []struct {
		name string
		disc *state.Disc
		want string
	}{
		// Relative to the API root, the version changing with the cover
		{"cover", &state.Disc{ID: "9c0bf40c", CoverModTime: modTime},
			fmt.Sprintf(`"cover":"discs/9c0bf40c/cover?v=%d"`, modTime.UnixMilli())},
		{"no cover", &state.Disc{ID: "9c0bf40c"}, `"cover":null`},
		{"unknown disc", &state.Disc{CoverModTime: modTime}, `"cover":null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := state.State{Disc: tt.disc, Playback: &mpdplayer.Playback{State: "stop"}}
			rec := serve(t, &fakeTuner{state: st}, http.MethodGet, "/player/status", nil)
			if got := rec.Body.String(); !strings.Contains(got, tt.want) {
				t.Errorf("body = %s, want it to hold %s", got, tt.want)
			}
		})
	}
}

// The cover URL of the status resolves to the cover route from the API root,
// under a proxy prefix too.
func TestStatusCoverURLResolves(t *testing.T) {
	for base, want := range map[string]string{
		"http://host:8019/":      "/discs/9c0bf40c/cover",
		"https://host/odio/api/": "/odio/api/discs/9c0bf40c/cover",
	} {
		b, err := url.Parse(base)
		if err != nil {
			t.Fatal(err)
		}
		cover := DiscCoverURL(&state.Disc{ID: "9c0bf40c", CoverModTime: time.Unix(1, 0)})
		if got := b.ResolveReference(&url.URL{Path: strings.Split(*cover, "?")[0]}).Path; got != want {
			t.Errorf("%s resolves the cover to %s, want %s", base, got, want)
		}
	}
}

func TestDiscCover(t *testing.T) {
	cover := filepath.Join(t.TempDir(), "cover.jpg")
	if err := os.WriteFile(cover, []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, path, cacheControl string
	}{
		{"versioned", "/discs/9c0bf40c/cover?v=1", "public, max-age=31536000, immutable"},
		// Without the version of the status, the cover may change at the same URL
		{"not versioned", "/discs/9c0bf40c/cover", "no-cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tuner := &fakeTuner{coverPath: cover}
			rec := serve(t, tuner, http.MethodGet, tt.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
			}
			if got := rec.Body.String(); got != "jpeg" {
				t.Errorf("body = %q, want the cover", got)
			}
			if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
				t.Errorf("Content-Type = %q, want image/jpeg", got)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cacheControl {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cacheControl)
			}
			if rec.Header().Get("Last-Modified") == "" {
				t.Error("no Last-Modified to check the cover against")
			}
			if want := []string{"disc_cover 9c0bf40c"}; !reflect.DeepEqual(tuner.calls, want) {
				t.Errorf("calls = %v, want %v", tuner.calls, want)
			}
		})
	}
}

func TestDiscCoverErrors(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		tuner    *fakeTuner
		want     int
		wantCall bool
	}{
		{"no cover", "/discs/9c0bf40c/cover", &fakeTuner{coverErr: fs.ErrNotExist}, http.StatusNotFound, true},
		{"cover file gone", "/discs/9c0bf40c/cover", &fakeTuner{coverPath: "/nonexistent/cover.jpg"}, http.StatusNotFound, true},
		{"MPD awaited", "/discs/9c0bf40c/cover", &fakeTuner{coverErr: mpdplayer.ErrMPD}, http.StatusBadGateway, true},
		{"cache unreadable", "/discs/9c0bf40c/cover", &fakeTuner{coverErr: fs.ErrPermission}, http.StatusInternalServerError, true},
		// Only a disc id reaches the tuner
		{"too short", "/discs/9c0bf40/cover", &fakeTuner{}, http.StatusNotFound, false},
		{"not hexadecimal", "/discs/9c0bf40g/cover", &fakeTuner{}, http.StatusNotFound, false},
		{"upper case", "/discs/9C0BF40C/cover", &fakeTuner{}, http.StatusNotFound, false},
		{"escaped path", "/discs/..%2F..%2Fetc/cover", &fakeTuner{}, http.StatusNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, tt.tuner, http.MethodGet, tt.path, nil)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if called := len(tt.tuner.calls) > 0; called != tt.wantCall {
				t.Errorf("calls = %v, want a call: %v", tt.tuner.calls, tt.wantCall)
			}
		})
	}
}

func TestPlaybackCoverURL(t *testing.T) {
	disc := &state.Disc{ID: "9c0bf40c", CoverModTime: time.Unix(1, 0)}
	list := []webradios.Webradio{
		{URL: "https://radio.example/live", Image: "https://radio.example/logo.png"},
		{URL: "https://other.example/live", Image: "logo.webp"},
	}
	started := &webradios.Webradio{URL: "https://started.example/live", Image: "https://started.example/logo.png"}
	song := mpdplayer.Playback{Source: mpdplayer.SourceLibrary, File: "a.flac", Modified: "2026-12-06T20:00:00Z"}
	songURL := "player/cover?v=" + songCoverVersion(song)
	tests := []struct {
		name string
		pb   mpdplayer.Playback
		disc *state.Disc
		want string
	}{
		{"webradio not saved", mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: started.URL}, disc, started.Image},
		{"disc", mpdplayer.Playback{Source: mpdplayer.SourceDisc, File: "cdda:///1"}, disc, *DiscCoverURL(disc)},
		{"disc without cover", mpdplayer.Playback{Source: mpdplayer.SourceDisc, File: "cdda:///1"}, &state.Disc{}, ""},
		{"disc gone", mpdplayer.Playback{Source: mpdplayer.SourceDisc, File: "cdda:///1"}, nil, ""},
		// The disc in the drive is not what plays
		{"library", song, disc, songURL},
		{"webradio", mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: "https://radio.example/live"}, disc, "https://radio.example/logo.png"},
		{"webradio without a URL as logo", mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: "https://other.example/live"}, disc, ""},
		{"stream", mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: "https://unknown.example/live"}, disc, ""},
		{"no song", mpdplayer.Playback{State: "stop"}, disc, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ""
			if url := PlaybackCoverURL(state.State{Playback: &tt.pb, Disc: tt.disc, Webradios: list, Stream: started}); url != nil {
				got = *url
			}
			if got != tt.want {
				t.Errorf("PlaybackCoverURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSongCoverVersion(t *testing.T) {
	song := mpdplayer.Playback{Source: mpdplayer.SourceMount, File: "MUSIC/a.flac", Modified: "2026-12-06T20:00:00Z"}
	other, modified := song, song
	other.File, modified.Modified = "MUSIC/b.flac", "2026-12-07T20:00:00Z"
	seen := map[string]bool{}
	for _, pb := range []mpdplayer.Playback{song, other, modified} {
		seen[songCoverVersion(pb)] = true
	}
	if len(seen) != 3 {
		t.Errorf("versions = %v, want one per song and modification", seen)
	}
}

func TestSongCover(t *testing.T) {
	const jpeg = "\xff\xd8\xff\xe0"
	song := mpdplayer.Playback{Source: mpdplayer.SourceMount, File: "MUSIC/a.flac"}
	version := songCoverVersion(song)
	tests := []struct {
		name         string
		query        string
		playback     *mpdplayer.Playback
		cover        string
		err          error
		want         int
		cacheControl string
		wantCall     bool
	}{
		{"versioned", "?v=" + version, &song, jpeg, nil, http.StatusOK, "public, max-age=86400", true},
		{"not versioned", "", &song, jpeg, nil, http.StatusOK, "no-cache", true},
		{"no cover", "?v=" + version, &song, "", fmt.Errorf("a: %w", mpdplayer.ErrNoCover), http.StatusNotFound, "public, max-age=300", true},
		{"no cover, not versioned", "", &song, "", mpdplayer.ErrNoCover, http.StatusNotFound, "", true},
		{"MPD error", "?v=" + version, &song, "", mpdplayer.ErrMPD, http.StatusBadGateway, "", true},
		{"not an image", "?v=" + version, &song, "<html><script>", nil, http.StatusNotFound, "public, max-age=300", true},
		// Cached as the cover of the song it was asked for
		{"another song since", "?v=0123456789abcdef", &song, jpeg, nil, http.StatusNotFound, "", false},
		{"stream", "", &mpdplayer.Playback{Source: mpdplayer.SourceStream, File: "http://radio/"}, jpeg, nil, http.StatusNotFound, "", false},
		{"no song", "", &mpdplayer.Playback{State: "stop"}, jpeg, nil, http.StatusNotFound, "", false},
		{"no connection to MPD", "", nil, jpeg, nil, http.StatusBadGateway, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tuner := &fakeTuner{state: state.State{Playback: tt.playback}, songCover: []byte(tt.cover), songCoverErr: tt.err}
			rec := serve(t, tuner, http.MethodGet, "/player/cover"+tt.query, nil)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cacheControl {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cacheControl)
			}
			if called := reflect.DeepEqual(tuner.calls, []string{"state", "song_cover MUSIC/a.flac"}); called != tt.wantCall {
				t.Errorf("calls = %v, want the cover read: %v", tuner.calls, tt.wantCall)
			}
			if tt.want != http.StatusOK {
				return
			}
			if got := rec.Body.String(); got != tt.cover {
				t.Errorf("body = %q, want the cover", got)
			}
			if got := rec.Header().Get("Content-Type"); got != "image/jpeg" {
				t.Errorf("Content-Type = %q, want image/jpeg", got)
			}
		})
	}
}

// Without the playback, MPD cannot be reached: neither the status nor the
// mounts are known, the last list possibly stale.
func TestStateWithoutPlayback(t *testing.T) {
	tuner := &fakeTuner{state: state.State{Mounts: []mpdplayer.Mount{{Name: "MYUSB"}}}}
	for _, path := range []string{"/player/status", "/player/mounts"} {
		if rec := serve(t, tuner, http.MethodGet, path, nil); rec.Code != http.StatusBadGateway {
			t.Errorf("GET %s: status = %d, want %d", path, rec.Code, http.StatusBadGateway)
		}
	}
}

func TestPlayerRoutesArePostOnly(t *testing.T) {
	tuner := &fakeTuner{}
	if rec := serve(t, tuner, http.MethodGet, "/player/disc/play", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
	if rec := serve(t, tuner, http.MethodPost, "/", nil); rec.Code != http.StatusNotFound {
		t.Errorf("POST / status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if len(tuner.calls) != 0 {
		t.Errorf("calls = %v, want none", tuner.calls)
	}
}

func TestCORS(t *testing.T) {
	origin := http.Header{"Origin": {"https://pwa.odio.love"}}

	rec := serve(t, &fakeTuner{}, http.MethodPost, "/player/stop", origin)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}

	rec = serve(t, &fakeTuner{}, http.MethodPost, "/player/stop", nil)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("Access-Control-Allow-Origin without Origin = %q, want none", got)
	}
}

func TestCORSPreflight(t *testing.T) {
	tuner := &fakeTuner{}
	rec := serve(t, tuner, http.MethodOptions, "/player/disc/eject", http.Header{"Origin": {"https://pwa.odio.love"}})
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, PUT, PATCH, DELETE, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
	if len(tuner.calls) != 0 {
		t.Errorf("preflight reached the tuner: %v", tuner.calls)
	}
}

func TestRunUnixSocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "api.sock")
	// A socket left behind by a crashed run is replaced
	stale, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = stale.Close()

	tuner := &fakeTuner{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- NewServer(Config{Socket: socket}, tuner).Run(ctx) }()

	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	var resp *http.Response
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if resp, err = client.Post("http://localhost/player/disc/eject", "", nil); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("POST over unix socket: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted || len(tuner.calls) != 1 {
		t.Errorf("status = %d, calls = %v", resp.StatusCode, tuner.calls)
	}
	if fi, err := os.Stat(socket); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, err = %v, want 0600", fi.Mode().Perm(), err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run() = %v, want nil after shutdown", err)
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Errorf("socket still present after shutdown: %v", err)
	}
}

func TestRunWithoutListener(t *testing.T) {
	if err := NewServer(Config{}, &fakeTuner{}).Run(context.Background()); err == nil {
		t.Error("Run() without port nor socket succeeded")
	}
}

// failingListener fails Accept for good, as a listener broken under the
// server would.
type failingListener struct{ net.Listener }

var errAccept = errors.New("accept failed")

func (failingListener) Accept() (net.Conn, error) { return nil, errAccept }

func TestServeStopsWhenAListenerFails(t *testing.T) {
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	broken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- NewServer(Config{}, &fakeTuner{}).serve(context.Background(), []net.Listener{tcp, failingListener{broken}})
	}()
	select {
	case err := <-done:
		if !errors.Is(err, errAccept) {
			t.Errorf("serve() = %v, want the accept error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve() kept running after a listener failed")
	}
	// The API is not left half up: the other listener is closed too
	if conn, err := net.Dial("tcp", tcp.Addr().String()); err == nil {
		_ = conn.Close()
		t.Error("the TCP listener still accepts connections")
	}
}
