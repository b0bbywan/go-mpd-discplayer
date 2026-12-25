package ui

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func getPath(t *testing.T, tuner *fakeTuner, path string) *httptest.ResponseRecorder {
	t.Helper()
	return get(t, newTestHandler(tuner), httptest.NewRequest(http.MethodGet, path, nil))
}

func TestPageSearch(t *testing.T) {
	tuner := &fakeTuner{}
	if body := getPath(t, tuner, "/").Body.String(); strings.Contains(body, `id="search"`) || strings.Contains(body, `id="results"`) {
		t.Errorf("a search in the page without a directory:\n%s", body)
	}
	tuner.directories = []string{"radiobrowser"}
	body := getPath(t, tuner, "/").Body.String()
	for _, want := range []string{
		`hx-get="search/radiobrowser"`, `name="countrycode"`, `name="language"`, `name="genre"`,
		`hx-get="search/radiobrowser/countries"`, `hx-get="search/radiobrowser/languages"`, `hx-get="search/radiobrowser/genres"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the page with a directory", want)
		}
	}
	// The browser filters the countries: their route has no name
	if got := strings.Count(body, "input changed delay"); got != 2 {
		t.Errorf("%d lists filtered by the server, want the languages and the genres", got)
	}
}

// shownStates are the values of the data-name elements of body that are not
// hidden, in order.
func shownStates(body, name string) []string {
	var shown []string
	for _, m := range regexp.MustCompile(`data-`+name+`="([^"]*)"( hidden)?`).FindAllStringSubmatch(body, -1) {
		if m[2] == "" {
			shown = append(shown, m[1])
		}
	}
	return shown
}

func TestSearch(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: `FIP "<b>"`, Country: "France", Codec: "AAC", Bitrate: 192, RadioBrowserUUID: "uuid"}
	other := webradios.Webradio{URL: "https://radio.example/other", Name: "Other"}
	tuner := &fakeTuner{found: []webradios.Webradio{fip, other}, more: true}
	tuner.SetWebradios([]webradios.Webradio{other})

	rec := getPath(t, tuner, "/search/radiobrowser?name=a+%26+b&genre=&limit=2&offset=2")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, Cache-Control = %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, want := range []string{
		"France · AAC 192",
		`hx-delete="player/webradios/` + other.ID() + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the results:\n%s", want, body)
		}
	}
	if got, want := shownStates(body, "saved"), []string{"", other.ID()}; !reflect.DeepEqual(got, want) {
		t.Errorf("stars shown = %q, want %q", got, want)
	}
	if want := (webradios.Query{Name: "a & b", Order: webradios.OrderPopularity, Limit: 2, Offset: 2}); tuner.directory != "radiobrowser" || tuner.query != want {
		t.Errorf("searched %+v in %q, want %+v", tuner.query, tuner.directory, want)
	}
	// Relative to the base of the page
	if next := `hx-get="search/radiobrowser?genre=&limit=2&name=a+%26+b&offset=4"`; !strings.Contains(html.UnescapeString(body), next) {
		t.Errorf("no %q in the results:\n%s", next, body)
	}

	// It is saved whole
	_, vals, _ := strings.Cut(body, `hx-vals="`)
	vals, _, _ = strings.Cut(vals, `"`)
	var got webradios.Webradio
	if err := json.Unmarshal([]byte(html.UnescapeString(vals)), &got); err != nil || !reflect.DeepEqual(got, fip) {
		t.Errorf("webradio posted = %+v, %v, want %+v", got, err, fip)
	}
}

// The result playing shows its badge in place of its play button, without the
// help of the CSS: a page opened before an update has the one of its time.
func TestSearchPlaying(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP"}
	other := webradios.Webradio{URL: "https://radio.example/other", Name: "Other"}
	for _, state := range []string{"play", "pause", "stop"} {
		tuner := &fakeTuner{found: []webradios.Webradio{fip, other}}
		tuner.SetPlayback(&mpdplayer.Playback{State: state, Source: mpdplayer.SourceStream, URL: fip.URL})
		shown := shownStates(getPath(t, tuner, "/search/radiobrowser").Body.String(), "state")
		want := []string{state, ""}
		if state == "stop" {
			want[0] = ""
		}
		if !reflect.DeepEqual(shown, want) {
			t.Errorf("%s: states shown = %q, want %q", state, shown, want)
		}
	}
}

// A station saved before its URL changed is not to be saved twice: its star
// removes the one saved, then saves it with its new URL.
func TestSearchSavedWithAnotherURL(t *testing.T) {
	saved := webradios.Webradio{URL: "https://radio.example/old", Name: "Old", RadioBrowserUUID: "uuid"}
	found := webradios.Webradio{URL: "https://radio.example/new", Name: "New", RadioBrowserUUID: "uuid"}
	tuner := &fakeTuner{found: []webradios.Webradio{found}}
	tuner.SetWebradios([]webradios.Webradio{saved})
	body := getPath(t, tuner, "/search/radiobrowser?name=new").Body.String()
	if got, want := shownStates(body, "saved"), []string{saved.ID()}; !reflect.DeepEqual(got, want) {
		t.Errorf("stars shown = %q, want %q", got, want)
	}
	if !strings.Contains(body, `hx-delete="player/webradios/`+found.ID()+`"`) {
		t.Errorf("no star to remove it once saved again:\n%s", body)
	}
}

func TestSearchNotSavable(t *testing.T) {
	tuner := &fakeTuner{found: []webradios.Webradio{{URL: "https://radio.example/fip", Name: "FIP"}}}
	body := getPath(t, tuner, "/search/radiobrowser").Body.String()
	if strings.Contains(body, "star") || !strings.Contains(body, "player/stream/play") || strings.Contains(body, "more") {
		t.Errorf("not a last page of webradios to play only:\n%s", body)
	}
}

func TestSearchEmpty(t *testing.T) {
	for _, tt := range []struct {
		path string
		more bool
		want bool
	}{
		{"/search/radiobrowser", false, true},
		{"/search/radiobrowser?offset=20", false, false},
		// All of the page was left out, not of the next ones
		{"/search/radiobrowser", true, false},
	} {
		body := getPath(t, &fakeTuner{more: tt.more}, tt.path).Body.String()
		if got := strings.Contains(body, "No webradio found"); got != tt.want {
			t.Errorf("%s, more %t: empty = %t, want %t", tt.path, tt.more, got, tt.want)
		}
	}
}

func TestFilterValues(t *testing.T) {
	tuner := &fakeTuner{values: []webradios.FilterValue{{Value: "FR", Name: "France", Webradios: 3207}, {Value: "r&b", Name: "r&b", Webradios: 5}}, more: true}
	rec := getPath(t, tuner, "/search/radiobrowser/genres?name=r%26b")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Cache-Control"), "max-age") {
		t.Errorf("status = %d, Cache-Control = %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, want := range []string{
		`data-value="FR"`, `<span class="code">FR</span>`, `<span class="name">France</span>`, "3207",
		`data-value="r&amp;b"`, `hx-get="search/radiobrowser/genres?name=r%26b&amp;offset=20"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the values:\n%s", want, body)
		}
	}
	if strings.Contains(body, `<span class="code">r&amp;b</span>`) {
		t.Error("a genre is shown with a code")
	}
}

// The errors are the ones of the web API, never cached.
func TestSearchErrors(t *testing.T) {
	for _, tt := range []struct {
		path string
		err  error
		want int
	}{
		{"/search/radiobrowser?limit=0", nil, http.StatusBadRequest},
		{"/search/radiobrowser", fmt.Errorf("x: %w", webradios.ErrUnavailable), http.StatusBadGateway},
		{"/search/radiobrowser/countries?name=france", nil, http.StatusBadRequest},
		{"/search/radiobrowser/codecs", fmt.Errorf("x: %w", webradios.ErrUnknownFilter), http.StatusNotFound},
	} {
		rec := getPath(t, &fakeTuner{err: tt.err}, tt.path)
		if rec.Code != tt.want || rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%s: status = %d, Cache-Control = %q, want %d without", tt.path, rec.Code, rec.Header().Get("Cache-Control"), tt.want)
		}
	}
}
