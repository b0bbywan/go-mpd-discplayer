package webradios

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

// Playlist is the name of the playlist of the webradios in MPD.
const Playlist = "Webradios"

// ErrNoFolder is returned while the playlist folder of MPD is unknown.
var ErrNoFolder = errors.New("webradios unavailable: the playlist folder of MPD is unknown")

const extinfTag = "#EXTINF:"

// Parse reads an extended M3U playlist. The comment lines before an entry are
// its own. A URL listed twice is kept once, the first time.
func Parse(r io.Reader) ([]Webradio, error) {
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
		case strings.HasPrefix(line, "#"):
			if !parseTag(&w, line) {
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

func parseTag(w *Webradio, line string) bool {
	key, value, ok := strings.Cut(strings.TrimPrefix(line, "#"), ":")
	if !ok || key == "" {
		return false
	}
	value = strings.TrimSpace(value)
	for f, v := range reflect.ValueOf(w).Elem().Fields() {
		if f.Tag.Get("m3u") != key {
			continue
		}
		if v.CanInt() {
			n, _ := strconv.Atoi(value)
			v.SetInt(int64(n))
		} else {
			v.SetString(value)
		}
		return true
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

// Format writes list as an extended M3U playlist. Each #EXTINF has its name
// alone after the comma: MPD drops it when attributes come before.
func Format(out io.Writer, list []Webradio) error {
	w := bufio.NewWriter(out)
	_, _ = w.WriteString("#EXTM3U\n")
	for _, radio := range list {
		if radio.Name != "" {
			_, _ = fmt.Fprintf(w, "%s-1,%s\n", extinfTag, radio.Name)
		}
		for f, v := range reflect.ValueOf(radio).Fields() {
			tag := f.Tag.Get("m3u")
			if tag == "" || v.IsZero() || v.CanInt() && v.Int() < 0 {
				continue
			}
			_, _ = fmt.Fprintf(w, "#%s:%v\n", tag, v)
		}
		for _, line := range radio.other {
			_, _ = fmt.Fprintln(w, line)
		}
		_, _ = fmt.Fprintln(w, radio.URL)
	}
	return w.Flush()
}

// File is the webradio playlist, in the playlist folder of MPD.
type File string

// NewFile is the webradio playlist of the MPD playlist folder dir.
func NewFile(dir string) File {
	return File(filepath.Join(dir, Playlist+".m3u"))
}

// Read reads the webradios of the playlist, none when it does not exist yet.
func (f File) Read() ([]Webradio, error) {
	file, err := os.Open(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return []Webradio{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the webradios: %w", err)
	}
	defer func() { _ = file.Close() }()
	list, err := Parse(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read the webradios: %w", err)
	}
	return list, nil
}

// Write replaces the webradios of the playlist with list.
func (f File) Write(list []Webradio) error {
	// MPD does not create its playlist folder. Its parent missing too, the path
	// is wrong or not mounted.
	if err := os.Mkdir(filepath.Dir(string(f)), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("failed to write the webradios: %w", err)
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(string(f)); err == nil {
		mode = info.Mode().Perm()
	}
	// Written then renamed, so neither MPD nor a crash sees a partial file.
	// Not ending in .m3u, it is no playlist of MPD meanwhile.
	tmp, err := os.CreateTemp(filepath.Dir(string(f)), "."+Playlist+"-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to write the webradios: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = Format(tmp, list)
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
