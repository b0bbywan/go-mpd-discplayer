package webradios

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A playlist of WebradioDB, with what other clients write
const testPlaylist = `#EXTM3U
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

func TestParse(t *testing.T) {
	list, err := Parse(strings.NewReader(testPlaylist))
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
		t.Errorf("Parse() =\n%+v\nwant\n%+v", list, want)
	}
}

// What is written reads back the same, the lines of other clients included.
func TestFormat(t *testing.T) {
	list, err := Parse(strings.NewReader(testPlaylist))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := Format(&b, list); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b.String(), "\n#EXTINF:-1,Radio, with a comma\nhttps://radio.example/live\nhttp://added.example/by-mpd\n") {
		t.Errorf("an #EXTINF with attributes, which MPD drops, or an empty one:\n%s", b.String())
	}
	again, err := Parse(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, list) {
		t.Errorf("read back as\n%+v\nwant\n%+v", again, list)
	}
}

// The m3u tags are only checked here: a typo in one still compiles.
func TestTags(t *testing.T) {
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
	if err := Format(&b, []Webradio{radio}); err != nil {
		t.Fatal(err)
	}
	if b.String() != want {
		t.Errorf("Format() =\n%s\nwant\n%s", b.String(), want)
	}
	list, err := Parse(strings.NewReader(want))
	if err != nil || !reflect.DeepEqual(list, []Webradio{radio}) {
		t.Errorf("Parse() = %+v, %v, want %+v", list, err, radio)
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	f := NewFile(dir)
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

func TestFileWithoutFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "playlists")
	list := []Webradio{{URL: "https://radio.example/live", Name: "Radio"}}
	f := NewFile(dir)
	if err := f.Write(list); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Read(); err != nil || !reflect.DeepEqual(got, list) {
		t.Errorf("Read() = %v, %v, want %v", got, err, list)
	}

	missing := filepath.Join(t.TempDir(), "missing")
	if err := NewFile(filepath.Join(missing, "playlists")).Write(list); err == nil {
		t.Error("Write() error = nil without the parent of the folder")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the parent of the folder is created")
	}
}
