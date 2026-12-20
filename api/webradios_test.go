package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/state"
)

var jsonHeader = http.Header{"Content-Type": {"application/json"}}

func TestListWebradios(t *testing.T) {
	fip := state.Webradio{URL: "https://radio.example/fip", Name: "FIP", Country: "France", Bitrate: 128}
	player := &fakePlayer{state: state.State{Webradios: []state.Webradio{fip, {URL: "http://added.example/"}}}}
	rec := serve(t, player, http.MethodGet, "/player/webradios", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{
			"id": fip.ID(), "name": "FIP", "url": fip.URL, "genre": nil, "image": nil, "homepage": nil,
			"country": "France", "region": nil, "language": nil, "description": nil, "codec": nil,
			"bitrate": 128.0, "radiobrowser_uuid": nil,
		},
		{
			"id": state.Webradio{URL: "http://added.example/"}.ID(), "name": nil, "url": "http://added.example/",
			"genre": nil, "image": nil, "homepage": nil, "country": nil, "region": nil, "language": nil,
			"description": nil, "codec": nil, "bitrate": nil, "radiobrowser_uuid": nil,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v,\nwant %v", got, want)
	}

	player.state.Webradios = []state.Webradio{}
	if rec := serve(t, player, http.MethodGet, "/player/webradios", nil); rec.Body.String() != "[]\n" {
		t.Errorf("body = %q without webradios, want []", rec.Body.String())
	}
	player.state.Webradios = nil
	if rec := serve(t, player, http.MethodGet, "/player/webradios", nil); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d without the playlist folder, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestWebradioRoutes(t *testing.T) {
	const id = "0123456789abcdef"
	body := `{"name": " FIP ", "url": "https://radio.example/fip", "bitrate": 128}`
	tests := []struct {
		method, path, body string
		err                error
		want               int
		call               string
	}{
		{http.MethodPost, "/player/webradios", body, nil, http.StatusCreated, "add_webradio FIP https://radio.example/fip"},
		{http.MethodPost, "/player/webradios", body, state.ErrWebradioExists, http.StatusConflict, "add_webradio FIP https://radio.example/fip"},
		{http.MethodPost, "/player/webradios", body, state.ErrNoWebradios, http.StatusNotFound, "add_webradio FIP https://radio.example/fip"},
		{http.MethodPut, "/player/webradios/" + id, body, nil, http.StatusOK, "update_webradio " + id + " FIP https://radio.example/fip"},
		{http.MethodPut, "/player/webradios/" + id, body, state.ErrUnknownWebradio, http.StatusNotFound, "update_webradio " + id + " FIP https://radio.example/fip"},
		{http.MethodPatch, "/player/webradios/" + id, `{"image": "https://radio.example/logo.png"}`, nil, http.StatusOK, "patch_webradio " + id},
		{http.MethodPatch, "/player/webradios/" + id, `{}`, state.ErrUnknownWebradio, http.StatusNotFound, "patch_webradio " + id},
		{http.MethodPatch, "/player/webradios/" + id, `{}`, state.ErrWebradioExists, http.StatusConflict, "patch_webradio " + id},
		{http.MethodDelete, "/player/webradios/" + id, "", nil, http.StatusNoContent, "remove_webradio " + id},
		{http.MethodPost, "/player/webradios/" + id + "/play", "", nil, http.StatusAccepted, "play_webradio " + id},
		{http.MethodPost, "/player/webradios/" + id + "/play", "", fmt.Errorf("x: %w", state.ErrUnknownWebradio), http.StatusNotFound, "play_webradio " + id},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s %s %v", tt.method, tt.path, tt.err), func(t *testing.T) {
			player := &fakePlayer{err: tt.err}
			rec := serveBody(t, player, tt.method, tt.path, jsonHeader, tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tt.want, rec.Body.String())
			}
			if !reflect.DeepEqual(player.calls, []string{tt.call}) {
				t.Errorf("calls = %v, want %q", player.calls, tt.call)
			}
			if tt.err == nil && tt.body != "" {
				var saved webradioResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.ID == "" || *saved.Name != "FIP" {
					t.Errorf("body = %s, %v, want the webradio saved", rec.Body.String(), err)
				}
				if got := rec.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q", got)
				}
			}
		})
	}
}

func TestWebradioValidation(t *testing.T) {
	for _, body := range []string{
		`{"url": "https://radio.example/"}`,
		`{"name": "  ", "url": "https://radio.example/"}`,
		`{"name": "A", "url": "file:///etc/passwd"}`,
		`{"name": "A", "url": "music/a.flac"}`,
		// A line break would write a line of its own in the playlist
		`{"name": "A\nhttp://other.example/", "url": "https://radio.example/"}`,
		`{"name": "A", "url": "https://radio.example/", "genre": "Jazz\rWorld"}`,
		`{"name": "A", "url": "https://radio.example/", "image": "javascript:alert(1)"}`,
		`{"name": "A", "url": "https://radio.example/", "homepage": "radio.example"}`,
		`{"name": "A", "url": "https://radio.example/", "bitrate": -1}`,
	} {
		player := &fakePlayer{}
		for _, route := range []struct{ method, path string }{
			{http.MethodPost, "/player/webradios"},
			{http.MethodPut, "/player/webradios/0123456789abcdef"},
		} {
			rec := serveBody(t, player, route.method, route.path, jsonHeader, body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s %s: status = %d, want %d", route.method, strings.ReplaceAll(body, "\n", `\n`), rec.Code, http.StatusBadRequest)
			}
		}
		if len(player.calls) != 0 {
			t.Errorf("calls = %v, want none", player.calls)
		}
	}
}

func TestPatchWebradioValidation(t *testing.T) {
	for _, body := range []string{
		`{"name": ""}`,
		`{"url": "ftp://radio.example/"}`,
		`{"image": "javascript:alert(1)"}`,
		`{"bitrate": -1}`,
		`{"genre": "Jazz\nWorld"}`,
		`{"bitrate": "128"}`,
		`[]`,
	} {
		player := &fakePlayer{}
		rec := serveBody(t, player, http.MethodPatch, "/player/webradios/0123456789abcdef", jsonHeader, body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", strings.ReplaceAll(body, "\n", `\n`), rec.Code, http.StatusBadRequest)
		}
	}
}

func TestPatchWebradio(t *testing.T) {
	w := state.Webradio{URL: "https://a/", Name: "A", Genre: "Jazz", Image: "https://a/logo", Bitrate: 128}
	tests := []struct {
		body string
		want state.Webradio
	}{
		{`{}`, w},
		{`{"name": null, "image": ""}`, state.Webradio{URL: "https://a/", Name: "A", Genre: "Jazz", Bitrate: 128}},
		{`{"image": " https://a/new "}`, state.Webradio{URL: "https://a/", Name: "A", Genre: "Jazz", Image: "https://a/new", Bitrate: 128}},
		{`{"bitrate": 0}`, state.Webradio{URL: "https://a/", Name: "A", Genre: "Jazz", Image: "https://a/logo"}},
	}
	for _, tt := range tests {
		got, err := patchWebradio(json.RawMessage(tt.body))(w)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: patchWebradio() = %+v, %v, want %+v", tt.body, got, err, tt.want)
		}
	}

	// Added by another client without a name, which the patch must then give
	unnamed := state.Webradio{URL: "https://a/"}
	if _, err := patchWebradio(json.RawMessage(`{"genre": "Jazz"}`))(unnamed); !errors.Is(err, errInvalidWebradio) {
		t.Errorf("patch leaving no name: error = %v, want errInvalidWebradio", err)
	}
	if _, err := patchWebradio(json.RawMessage(`{"name": "A", "genre": "Jazz"}`))(unnamed); err != nil {
		t.Errorf("patch giving the name: error = %v", err)
	}
}
