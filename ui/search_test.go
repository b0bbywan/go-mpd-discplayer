package ui

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func getPath(t *testing.T, player *fakePlayer, path string) *httptest.ResponseRecorder {
	t.Helper()
	return get(t, newTestHandler(player), httptest.NewRequest(http.MethodGet, path, nil))
}

func TestPageSearch(t *testing.T) {
	player := &fakePlayer{}
	if body := getPath(t, player, "/").Body.String(); strings.Contains(body, `id="search"`) || strings.Contains(body, `id="results"`) {
		t.Errorf("a search in the page without a directory:\n%s", body)
	}
	player.directories = []string{"radiobrowser"}
	body := getPath(t, player, "/").Body.String()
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

func TestSearch(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: `FIP "<b>"`, Country: "France", Codec: "AAC", Bitrate: 192, RadioBrowserUUID: "uuid"}
	other := webradios.Webradio{URL: "https://radio.example/other", Name: "Other"}
	player := &fakePlayer{found: []webradios.Webradio{fip, other}, more: true}
	player.SetWebradios([]webradios.Webradio{other})

	rec := getPath(t, player, "/search/radiobrowser?name=a+%26+b&genre=&limit=2&offset=2")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, Cache-Control = %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	for _, want := range []string{
		"France · AAC 192",
		`aria-pressed="false" data-id="` + fip.ID() + `"`,
		`aria-pressed="true" data-id="` + other.ID() + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the results:\n%s", want, body)
		}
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

func TestSearchNotSavable(t *testing.T) {
	player := &fakePlayer{found: []webradios.Webradio{{URL: "https://radio.example/fip", Name: "FIP"}}}
	body := getPath(t, player, "/search/radiobrowser").Body.String()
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
		body := getPath(t, &fakePlayer{more: tt.more}, tt.path).Body.String()
		if got := strings.Contains(body, "No webradio found"); got != tt.want {
			t.Errorf("%s, more %t: empty = %t, want %t", tt.path, tt.more, got, tt.want)
		}
	}
}

func TestFilterValues(t *testing.T) {
	player := &fakePlayer{values: []webradios.FilterValue{{Value: "FR", Name: "France", Webradios: 3207}, {Value: "r&b", Name: "r&b", Webradios: 5}}, more: true}
	rec := getPath(t, player, "/search/radiobrowser/genres?name=r%26b")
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
		rec := getPath(t, &fakePlayer{err: tt.err}, tt.path)
		if rec.Code != tt.want || rec.Header().Get("Cache-Control") != "" {
			t.Errorf("%s: status = %d, Cache-Control = %q, want %d without", tt.path, rec.Code, rec.Header().Get("Cache-Control"), tt.want)
		}
	}
}
