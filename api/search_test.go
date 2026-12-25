package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestParseSearch(t *testing.T) {
	const popularity = webradios.OrderPopularity
	tests := []struct {
		query string
		want  webradios.Query
		ok    bool
	}{
		{"", webradios.Query{Order: popularity, Limit: 20}, true},
		{"name=&limit=", webradios.Query{Order: popularity, Limit: 20}, true},
		{
			"name=fip+%26+co&genre=jazz&countrycode=fr&language=french&codec=MP3&bitrate_min=128&order=bitrate&limit=100&offset=200",
			webradios.Query{
				Name: "fip & co", Genre: "jazz", CountryCode: "FR", Language: "french", Codec: "MP3",
				BitrateMin: 128, Order: webradios.OrderBitrate, Limit: 100, Offset: 200,
			}, true,
		},
		{"order=name", webradios.Query{Order: webradios.OrderName, Limit: 20}, true},
		{query: "limit=0"},
		{query: "limit=101"},
		{query: "limit=ten"},
		{query: "offset=-1"},
		{query: "offset=2147483647"},
		{query: "bitrate_min=-1"},
		{query: "countrycode=France"},
		{query: "order=votes"},
		{query: "tag=jazz"},
		{query: "name=a&name=b"},
		{query: "name=%zz"},
	}
	for _, tt := range tests {
		got, err := ParseSearch(tt.query)
		if !tt.ok {
			if !errors.Is(err, errInvalidSearch) {
				t.Errorf("%q: error = %v, want errInvalidSearch", tt.query, err)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%q: ParseSearch() = %+v, %v, want %+v", tt.query, got, err, tt.want)
		}
	}
}

func TestSearchRoute(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP", RadioBrowserUUID: "bd561f63-26fa-4bd1-b986-aa5025d7870b"}
	player := &fakePlayer{found: []webradios.Webradio{fip}, more: true}
	rec := serve(t, player, http.MethodGet, "/webradios/radiobrowser?name=fip&limit=1&offset=3", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status = %d, Content-Type = %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	want := fmt.Sprintf("search_webradios radiobrowser %+v", webradios.Query{Name: "fip", Order: webradios.OrderPopularity, Limit: 1, Offset: 3})
	if !reflect.DeepEqual(player.calls, []string{want}) {
		t.Errorf("calls = %q, want %q", player.calls, want)
	}
	var got searchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	next := 4
	if want := (searchResponse{[]webradioResponse{newWebradioResponse(fip)}, pageResponse{1, 3, &next}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %s", rec.Body.String())
	}

	// It is saved as it was found, under the same id
	found, err := json.Marshal(got.Webradios[0])
	if err != nil {
		t.Fatal(err)
	}
	rec = serveBody(t, player, http.MethodPost, "/player/webradios", jsonHeader, string(found))
	var saved webradioResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusCreated || !reflect.DeepEqual(saved, got.Webradios[0]) {
		t.Errorf("saved = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSearchRouteLastPage(t *testing.T) {
	rec := serve(t, &fakePlayer{}, http.MethodGet, "/webradios/radiobrowser", nil)
	if want := `{"webradios":[],"limit":20,"offset":0,"next_offset":null}` + "\n"; rec.Body.String() != want {
		t.Errorf("body = %s, want %s", rec.Body.String(), want)
	}
}

func TestFilterValuesRoute(t *testing.T) {
	jazz := []webradios.FilterValue{{Value: "jazz", Name: "jazz", Webradios: 1200}}
	for _, tt := range []struct {
		path   string
		values []webradios.FilterValue
		more   bool
		call   string
		want   string
	}{
		{
			"genres?name=jaz&limit=1&offset=2", jazz, true, "genres {Name:jaz Limit:1 Offset:2}",
			`{"values":[{"value":"jazz","name":"jazz","webradios":1200}],"limit":1,"offset":2,"next_offset":3}`,
		},
		{"languages", nil, false, "languages {Name: Limit:20 Offset:0}", `{"values":[],"limit":20,"offset":0,"next_offset":null}`},
		{"countries", nil, false, "countries {Name: Limit:300 Offset:0}", `{"values":[],"limit":300,"offset":0,"next_offset":null}`},
	} {
		player := &fakePlayer{values: tt.values, more: tt.more}
		rec := serve(t, player, http.MethodGet, "/webradios/radiobrowser/"+tt.path, nil)
		if rec.Code != http.StatusOK || rec.Body.String() != tt.want+"\n" {
			t.Errorf("%s: %d %s, want %s", tt.path, rec.Code, rec.Body.String(), tt.want)
		}
		if want := []string{"webradio_filter_values radiobrowser " + tt.call}; !reflect.DeepEqual(player.calls, want) {
			t.Errorf("%s: calls = %q, want %q", tt.path, player.calls, want)
		}
	}
}

func TestFilterValuesRouteErrors(t *testing.T) {
	for _, tt := range []struct {
		path string
		err  error
		want int
	}{
		{"genres", fmt.Errorf("x: %w", webradios.ErrUnavailable), http.StatusBadGateway},
		{"codecs", fmt.Errorf("x: %w", webradios.ErrUnknownFilter), http.StatusNotFound},
		{"genres?limit=101", nil, http.StatusBadRequest},
		{"genres?genre=jazz", nil, http.StatusBadRequest},
		{"countries?name=france", nil, http.StatusBadRequest},
	} {
		player := &fakePlayer{err: tt.err}
		rec := serve(t, player, http.MethodGet, "/webradios/radiobrowser/"+tt.path, nil)
		if rec.Code != tt.want {
			t.Errorf("%s, %v: status = %d, want %d", tt.path, tt.err, rec.Code, tt.want)
		}
	}
}

func TestSearchRouteErrors(t *testing.T) {
	for _, tt := range []struct {
		query string
		err   error
		want  int
	}{
		{"", fmt.Errorf("x: %w", webradios.ErrUnavailable), http.StatusBadGateway},
		{"", fmt.Errorf("x: %w", webradios.ErrUnknownDirectory), http.StatusNotFound},
		{"?limit=1000", nil, http.StatusBadRequest},
	} {
		player := &fakePlayer{err: tt.err}
		rec := serve(t, player, http.MethodGet, "/webradios/radiobrowser"+tt.query, nil)
		if rec.Code != tt.want {
			t.Errorf("%q, %v: status = %d, want %d", tt.query, tt.err, rec.Code, tt.want)
		}
		if tt.err == nil && len(player.calls) != 0 {
			t.Errorf("an invalid search reached the player: %v", player.calls)
		}
	}
}
