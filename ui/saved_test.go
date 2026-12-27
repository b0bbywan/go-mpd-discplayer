package ui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

var resultName = regexp.MustCompile(`aria-label="Play ([^"]*)"`)

// searchNames are the names of the webradios of a page of results, in order.
func searchNames(t *testing.T, h http.Handler, query string) []string {
	t.Helper()
	rec := get(t, h, httptest.NewRequest(http.MethodGet, "/search/radiobrowser?"+query, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status = %d", query, rec.Code)
	}
	var names []string
	for _, m := range resultName.FindAllStringSubmatch(rec.Body.String(), -1) {
		names = append(names, m[1])
	}
	return names
}

func newSavedTestTuner() *fakeTuner {
	tuner := &fakeTuner{
		values: []webradios.FilterValue{{Value: "FR", Name: "France"}, {Value: "US", Name: "The United States Of America"}},
		found: []webradios.Webradio{
			{URL: "https://a.example/new", Name: "Found moved", RadioBrowserUUID: "a"},
			{URL: "https://b.example/", Name: "Found b"},
			{URL: "https://c.example/", Name: "Found c"},
		},
	}
	tuner.SetWebradios([]webradios.Webradio{
		{URL: "https://z.example/", Name: "Zed Jazz", Genre: "Jazz, Soul", Country: "France", Language: "french", Codec: "MP3", Bitrate: 128},
		{URL: "https://a.example/old", Name: "Alpha", Genre: "jazz", Country: "The United States Of America", Language: "english", Codec: "AAC", Bitrate: 320, RadioBrowserUUID: "a"},
		{URL: "https://b.example/", Name: "By hand"},
	})
	return tuner
}

func TestSearchSavedFirst(t *testing.T) {
	for _, tt := range []struct {
		query string
		want  []string
	}{
		// "Found moved" is Alpha, "Found b" is By hand: there only when they do
		// not match
		{"name=jazz", []string{"Zed Jazz", "Found moved", "Found b", "Found c"}},
		{"name=ALPHA", []string{"Alpha", "Found b", "Found c"}},
		{"name=hand", []string{"By hand", "Found moved", "Found c"}},
		{"genre=jazz", []string{"Zed Jazz", "Alpha", "Found b", "Found c"}},
		{"genre=jazz&order=name", []string{"Alpha", "Zed Jazz", "Found b", "Found c"}},
		{"genre=jazz&order=bitrate", []string{"Alpha", "Zed Jazz", "Found b", "Found c"}},
		{"language=french", []string{"Zed Jazz", "Found moved", "Found b", "Found c"}},
		{"codec=mp3", []string{"Zed Jazz", "Found moved", "Found b", "Found c"}},
		{"bitrate_min=200", []string{"Alpha", "Found b", "Found c"}},
		{"countrycode=US", []string{"Alpha", "Found b", "Found c"}},
		{"countrycode=FR&genre=jazz", []string{"Zed Jazz", "Found moved", "Found b", "Found c"}},
		{"countrycode=DE", []string{"Found moved", "Found b", "Found c"}},
		// On the first page only, but left out of the others
		{"genre=jazz&offset=20", []string{"Found b", "Found c"}},
	} {
		if got := searchNames(t, newTestHandler(newSavedTestTuner()), tt.query); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: webradios = %q, want %q", tt.query, got, tt.want)
		}
	}
}

// Sorting the matches leaves the webradios of the state in their order.
func TestSearchSavedKeepsState(t *testing.T) {
	tuner := newSavedTestTuner()
	want := newSavedTestTuner().State().Webradios
	searchNames(t, newTestHandler(tuner), "order=name")
	if got := tuner.State().Webradios; !reflect.DeepEqual(got, want) {
		t.Errorf("webradios of the state = %+v, want %+v", got, want)
	}
}

func TestSearchCountriesAskedOnce(t *testing.T) {
	tuner := newSavedTestTuner()
	h := newTestHandler(tuner)

	// No saved webradio has this name, whatever its country
	searchNames(t, h, "name=nope&countrycode=FR")
	if tuner.valuesCalls != 0 {
		t.Errorf("countries asked %d times without a webradio to check", tuner.valuesCalls)
	}

	// What the directory found is shown all the same, and the countries are asked
	// again
	tuner.valuesErr = errors.New("unavailable")
	if got, want := searchNames(t, h, "countrycode=FR"), []string{"Found moved", "Found b", "Found c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("webradios = %q without the countries, want %q", got, want)
	}
	tuner.valuesErr = nil
	for range 2 {
		if got := searchNames(t, h, "countrycode=FR"); len(got) == 0 || got[0] != "Zed Jazz" {
			t.Errorf("webradios = %q, want Zed Jazz first", got)
		}
	}
	if tuner.valuesCalls != 2 {
		t.Errorf("countries asked %d times, want 2: a failure, then once", tuner.valuesCalls)
	}
}
