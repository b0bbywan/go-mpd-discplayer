package state

import (
	"bufio"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// WebradioPlaylist is the name of the playlist of the webradios in MPD.
const WebradioPlaylist = "Webradios"

var (
	// ErrUnknownWebradio is returned for an id that is not one of a webradio.
	ErrUnknownWebradio = errors.New("no webradio with this id")
	// ErrWebradioExists is returned for a URL already saved as a webradio.
	ErrWebradioExists = errors.New("a webradio with this URL is already saved")
)

// Webradio is a stream saved in the webradio playlist. Its fields are the ones
// of WebradioDB and radio-browser.
type Webradio struct {
	URL              string
	Name             string
	Genre            string
	Image            string // URL of its logo
	Homepage         string
	Country          string
	Region           string
	Language         string
	Description      string
	Codec            string
	Bitrate          int // kbit/s, 0 when unknown
	RadioBrowserUUID string

	// other lines of the playlist about it, written by another client, kept
	other []string
}

// ID identifies the webradio by its URL, which a playlist holds once.
func (w Webradio) ID() string {
	h := fnv.New64a()
	_, _ = io.WriteString(h, w.URL)
	return fmt.Sprintf("%016x", h.Sum64())
}

// webradioTags are the comment lines of a webradio after its #EXTINF, in the
// format of WebradioDB and myMPD: MPD keeps the name of #EXTINF and skips them.
var webradioTags = []struct {
	tag   string
	field func(*Webradio) *string
}{
	{"#EXTGENRE:", func(w *Webradio) *string { return &w.Genre }},
	{"#EXTIMG:", func(w *Webradio) *string { return &w.Image }},
	{"#HOMEPAGE:", func(w *Webradio) *string { return &w.Homepage }},
	{"#COUNTRY:", func(w *Webradio) *string { return &w.Country }},
	{"#REGION:", func(w *Webradio) *string { return &w.Region }},
	{"#LANGUAGE:", func(w *Webradio) *string { return &w.Language }},
	{"#DESCRIPTION:", func(w *Webradio) *string { return &w.Description }},
	{"#CODEC:", func(w *Webradio) *string { return &w.Codec }},
	{"#RADIOBROWSERUUID:", func(w *Webradio) *string { return &w.RadioBrowserUUID }},
}

const (
	extinfTag  = "#EXTINF:"
	bitrateTag = "#BITRATE:"
)

// ParseWebradios reads an extended M3U playlist. The comment lines before an
// entry are its own. A URL listed twice is kept once, the first time.
func ParseWebradios(r io.Reader) ([]Webradio, error) {
	list := []Webradio{}
	seen := map[string]bool{}
	var w Webradio
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case line == "", line == "#EXTM3U":
		case strings.HasPrefix(line, extinfTag):
			w.Name = extinfName(line)
		case strings.HasPrefix(line, bitrateTag):
			w.Bitrate, _ = strconv.Atoi(strings.TrimSpace(line[len(bitrateTag):]))
		case strings.HasPrefix(line, "#"):
			if !parseWebradioTag(&w, line) {
				w.other = append(w.other, line)
			}
		default:
			w.URL = line
			if !seen[w.URL] {
				seen[w.URL] = true
				list = append(list, w)
			}
			w = Webradio{}
		}
	}
	return list, scanner.Err()
}

func parseWebradioTag(w *Webradio, line string) bool {
	for _, t := range webradioTags {
		if value, ok := strings.CutPrefix(line, t.tag); ok {
			*t.field(w) = strings.TrimSpace(value)
			return true
		}
	}
	return false
}

// extinfName is the title of an #EXTINF line, after its duration and its
// attributes, whose quoted values may hold commas.
func extinfName(line string) string {
	quoted := false
	for i, c := range line {
		switch {
		case c == '"':
			quoted = !quoted
		case c == ',' && !quoted:
			return strings.TrimSpace(line[i+1:])
		}
	}
	return ""
}

// FormatWebradios writes list as an extended M3U playlist. Each #EXTINF has
// its name alone after the comma: MPD drops it when attributes come before.
func FormatWebradios(out io.Writer, list []Webradio) error {
	w := bufio.NewWriter(out)
	_, _ = w.WriteString("#EXTM3U\n")
	for _, radio := range list {
		if radio.Name != "" {
			_, _ = fmt.Fprintf(w, "%s-1,%s\n", extinfTag, radio.Name)
		}
		for _, t := range webradioTags {
			if value := *t.field(&radio); value != "" {
				_, _ = fmt.Fprintf(w, "%s%s\n", t.tag, value)
			}
		}
		if radio.Bitrate > 0 {
			_, _ = fmt.Fprintf(w, "%s%d\n", bitrateTag, radio.Bitrate)
		}
		for _, line := range radio.other {
			_, _ = fmt.Fprintln(w, line)
		}
		_, _ = fmt.Fprintln(w, radio.URL)
	}
	return w.Flush()
}

// WebradioFile is the webradio playlist, in the playlist folder of MPD.
type WebradioFile string

// NewWebradioFile is the webradio playlist of the MPD playlist folder dir.
func NewWebradioFile(dir string) WebradioFile {
	return WebradioFile(filepath.Join(dir, WebradioPlaylist+".m3u"))
}

// Read reads the webradios of the playlist, none when it does not exist yet.
func (f WebradioFile) Read() ([]Webradio, error) {
	file, err := os.Open(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return []Webradio{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the webradios: %w", err)
	}
	defer func() { _ = file.Close() }()
	list, err := ParseWebradios(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read the webradios: %w", err)
	}
	return list, nil
}

// Write replaces the webradios of the playlist with list.
func (f WebradioFile) Write(list []Webradio) error {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(string(f)); err == nil {
		mode = info.Mode().Perm()
	}
	// Written then renamed, so neither MPD nor a crash sees a partial file.
	// Not ending in .m3u, it is no playlist of MPD meanwhile.
	tmp, err := os.CreateTemp(filepath.Dir(string(f)), "."+WebradioPlaylist+"-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to write the webradios: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = FormatWebradios(tmp, list)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), string(f))
	}
	if err != nil {
		return fmt.Errorf("failed to write the webradios: %w", err)
	}
	return nil
}

// ErrNoWebradios is returned while the playlist folder of MPD is unknown.
var ErrNoWebradios = errors.New("webradios unavailable: the playlist folder of MPD is unknown")

// FindWebradio is the position of the webradio id in list.
func FindWebradio(list []Webradio, id string) (int, error) {
	for i, w := range list {
		if w.ID() == id {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%s: %w", id, ErrUnknownWebradio)
}

// AddWebradio returns list with w at its end, unless its URL is in it.
func AddWebradio(list []Webradio, w Webradio) ([]Webradio, error) {
	if _, err := FindWebradio(list, w.ID()); err == nil {
		return nil, fmt.Errorf("%s: %w", w.URL, ErrWebradioExists)
	}
	return append(list[:len(list):len(list)], w), nil
}

// UpdateWebradio returns list with the webradio id replaced by w, which keeps
// its place and the lines of other clients.
func UpdateWebradio(list []Webradio, id string, w Webradio) ([]Webradio, error) {
	i, err := FindWebradio(list, id)
	if err != nil {
		return nil, err
	}
	if j, err := FindWebradio(list, w.ID()); err == nil && j != i {
		return nil, fmt.Errorf("%s: %w", w.URL, ErrWebradioExists)
	}
	w.other = list[i].other
	updated := slices.Clone(list)
	updated[i] = w
	return updated, nil
}

// RemoveWebradio returns list without the webradio id.
func RemoveWebradio(list []Webradio, id string) ([]Webradio, error) {
	i, err := FindWebradio(list, id)
	if err != nil {
		return nil, err
	}
	return slices.Delete(slices.Clone(list), i, i+1), nil
}
