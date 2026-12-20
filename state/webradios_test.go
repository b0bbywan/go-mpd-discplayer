package state

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// A playlist of WebradioDB, with what other clients write
const webradioPlaylist = `#EXTM3U
#EXTINF:-1,FIP
#EXTGENRE:Jazz, World Music
#PLAYLIST:FIP
#EXTIMG:https://example.org/fip.webp
#HOMEPAGE:https://www.radiofrance.fr/fip
#COUNTRY:France
#LANGUAGE:French
#CODEC:MP3
#BITRATE:128
#RADIOBROWSERUUID:7b6aca3d-dfa3-47dd-9f57-820b04c3f339
http://direct.fipradio.fr/live/fip-midfi.mp3

#EXTINF:-1 tvg-logo="a,b.png",Radio, with a comma
https://radio.example/live
http://added.example/by-mpd
http://direct.fipradio.fr/live/fip-midfi.mp3
`

func TestParseWebradios(t *testing.T) {
	list, err := ParseWebradios(strings.NewReader(webradioPlaylist))
	if err != nil {
		t.Fatal(err)
	}
	want := []Webradio{
		{
			URL: "http://direct.fipradio.fr/live/fip-midfi.mp3", Name: "FIP", Genre: "Jazz, World Music",
			Image: "https://example.org/fip.webp", Homepage: "https://www.radiofrance.fr/fip",
			Country: "France", Language: "French", Codec: "MP3", Bitrate: 128,
			RadioBrowserUUID: "7b6aca3d-dfa3-47dd-9f57-820b04c3f339",
			other:            []string{"#PLAYLIST:FIP"},
		},
		{URL: "https://radio.example/live", Name: "Radio, with a comma"},
		// Added by another client: no name
		{URL: "http://added.example/by-mpd"},
	}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("ParseWebradios() =\n%+v\nwant\n%+v", list, want)
	}
}

// What is written reads back the same, the lines of other clients included.
func TestFormatWebradios(t *testing.T) {
	list, err := ParseWebradios(strings.NewReader(webradioPlaylist))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := FormatWebradios(&b, list); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b.String(), "\n#EXTINF:-1,Radio, with a comma\nhttps://radio.example/live\nhttp://added.example/by-mpd\n") {
		t.Errorf("an #EXTINF with attributes, which MPD drops, or an empty one:\n%s", b.String())
	}
	again, err := ParseWebradios(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, list) {
		t.Errorf("read back as\n%+v\nwant\n%+v", again, list)
	}
}

// The m3u tags are only checked here: a typo in one still compiles.
func TestWebradioTags(t *testing.T) {
	radio := Webradio{
		URL: "https://radio.example/live", Name: "Radio", Genre: "Jazz",
		Image: "https://radio.example/logo.png", Homepage: "https://radio.example/",
		Country: "France", Region: "Bretagne", Language: "French", Description: "A radio: live",
		Codec: "MP3", RadioBrowserUUID: "7b6aca3d", Bitrate: 128,
	}
	for f, v := range reflect.ValueOf(radio).Fields() {
		if f.IsExported() && v.IsZero() {
			t.Errorf("%s is not covered by this test", f.Name)
		}
	}
	const want = `#EXTM3U
#EXTINF:-1,Radio
#EXTGENRE:Jazz
#EXTIMG:https://radio.example/logo.png
#HOMEPAGE:https://radio.example/
#COUNTRY:France
#REGION:Bretagne
#LANGUAGE:French
#DESCRIPTION:A radio: live
#CODEC:MP3
#RADIOBROWSERUUID:7b6aca3d
#BITRATE:128
https://radio.example/live
`
	var b strings.Builder
	if err := FormatWebradios(&b, []Webradio{radio}); err != nil {
		t.Fatal(err)
	}
	if b.String() != want {
		t.Errorf("FormatWebradios() =\n%s\nwant\n%s", b.String(), want)
	}
	list, err := ParseWebradios(strings.NewReader(want))
	if err != nil || !reflect.DeepEqual(list, []Webradio{radio}) {
		t.Errorf("ParseWebradios() = %+v, %v, want %+v", list, err, radio)
	}
}

func TestWebradioFile(t *testing.T) {
	dir := t.TempDir()
	f := NewWebradioFile(dir)
	if list, err := f.Read(); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("Read() of no file = %v, %v, want an empty list", list, err)
	}
	list := []Webradio{{URL: "https://radio.example/live", Name: "Radio"}}
	if err := f.Write(list); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Read(); err != nil || !reflect.DeepEqual(got, list) {
		t.Errorf("Read() = %v, %v, want %v", got, err, list)
	}
	if err := os.Chmod(string(f), 0o664); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(string(f)); err != nil || info.Mode().Perm() != 0o664 {
		t.Errorf("mode = %v, %v, want the one of the file replaced", info.Mode().Perm(), err)
	}
	// Nothing left behind for MPD to list
	if names, _ := filepath.Glob(filepath.Join(dir, "*")); len(names) != 1 {
		t.Errorf("files = %v, want the playlist alone", names)
	}
}

func TestWebradioID(t *testing.T) {
	a, b := Webradio{URL: "https://a.example/", Name: "A"}, Webradio{URL: "https://b.example/", Name: "A"}
	if a.ID() == b.ID() || a.ID() != (Webradio{URL: a.URL}).ID() || len(a.ID()) != 16 {
		t.Errorf("ids %q and %q, want one per URL, whatever the name", a.ID(), b.ID())
	}
}

func TestWebradioChanges(t *testing.T) {
	a := Webradio{URL: "https://a.example/", Name: "A", other: []string{"#PLAYLIST:A"}}
	b := Webradio{URL: "https://b.example/", Name: "B"}
	list := []Webradio{a, b}
	snapshot := slices.Clone(list)

	if _, err := AddWebradio(list, Webradio{URL: a.URL, Name: "Again"}); !errors.Is(err, ErrWebradioExists) {
		t.Errorf("AddWebradio() of a URL saved: error = %v, want ErrWebradioExists", err)
	}
	c := Webradio{URL: "https://c.example/", Name: "C"}
	if got, err := AddWebradio(list, c); err != nil || !reflect.DeepEqual(got, []Webradio{a, b, c}) {
		t.Errorf("AddWebradio() = %v, %v", got, err)
	}

	// A new URL, its place and the lines of other clients kept
	renamed := Webradio{URL: "https://a2.example/", Name: "A2"}
	got, err := UpdateWebradio(list, a.ID(), renamed)
	renamed.other = a.other
	if err != nil || !reflect.DeepEqual(got, []Webradio{renamed, b}) {
		t.Errorf("UpdateWebradio() = %v, %v", got, err)
	}
	if _, err := UpdateWebradio(list, a.ID(), Webradio{URL: b.URL}); !errors.Is(err, ErrWebradioExists) {
		t.Errorf("UpdateWebradio() to the URL of another: error = %v, want ErrWebradioExists", err)
	}
	if _, err := UpdateWebradio(list, a.ID(), Webradio{URL: a.URL, Name: "Same URL"}); err != nil {
		t.Errorf("UpdateWebradio() keeping its URL: error = %v", err)
	}

	if got, err := RemoveWebradio(list, a.ID()); err != nil || !reflect.DeepEqual(got, []Webradio{b}) {
		t.Errorf("RemoveWebradio() = %v, %v", got, err)
	}
	for name, err := range map[string]error{
		"update": func() error { _, err := UpdateWebradio(list, "nope", b); return err }(),
		"remove": func() error { _, err := RemoveWebradio(list, "nope"); return err }(),
	} {
		if !errors.Is(err, ErrUnknownWebradio) {
			t.Errorf("%s of an unknown id: error = %v, want ErrUnknownWebradio", name, err)
		}
	}
	// The state is never changed in place
	if !reflect.DeepEqual(list, snapshot) {
		t.Errorf("list changed to %v", list)
	}
}
