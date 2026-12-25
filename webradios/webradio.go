// Package webradios holds the webradios saved in a playlist of MPD, and what
// searches others in the directories of the web.
package webradios

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

var (
	// ErrUnknown is returned for an id that is not one of a webradio.
	ErrUnknown = errors.New("no webradio with this id")
	// ErrExists is returned for a URL already saved as a webradio.
	ErrExists = errors.New("a webradio with this URL is already saved")
	// ErrInvalid is returned for a webradio that cannot be saved.
	ErrInvalid = errors.New("invalid webradio")
)

// Webradio is a stream saved in the webradio playlist. Its fields are the ones
// of WebradioDB and radio-browser. Those with an m3u tag are comment lines after
// its #EXTINF, written in the order of the struct, in the format of WebradioDB
// and myMPD: MPD keeps the name of #EXTINF and skips them.
type Webradio struct {
	URL              string `json:"url"`
	Name             string `json:"name"`
	Genre            string `json:"genre" m3u:"EXTGENRE"`
	Image            string `json:"image" m3u:"EXTIMG"` // URL of its logo
	Homepage         string `json:"homepage" m3u:"HOMEPAGE"`
	Country          string `json:"country" m3u:"COUNTRY"`
	Region           string `json:"region" m3u:"REGION"`
	Language         string `json:"language" m3u:"LANGUAGE"`
	Description      string `json:"description" m3u:"DESCRIPTION"`
	Codec            string `json:"codec" m3u:"CODEC"`
	RadioBrowserUUID string `json:"radiobrowser_uuid" m3u:"RADIOBROWSERUUID"`
	Bitrate          int    `json:"bitrate" m3u:"BITRATE"` // kbit/s, 0 when unknown

	// other lines of the playlist about it, written by another client, kept
	other []string
}

// ID identifies the webradio by its URL, which a playlist holds once.
func (w Webradio) ID() string {
	h := fnv.New64a()
	_, _ = io.WriteString(h, w.URL)
	return fmt.Sprintf("%016x", h.Sum64())
}

// SameStation tells whether w and o are the same station. Their URLs may differ:
// Radio Browser keeps the id of a station whose URL has changed.
func (w Webradio) SameStation(o Webradio) bool {
	return w.URL == o.URL || w.RadioBrowserUUID != "" && w.RadioBrowserUUID == o.RadioBrowserUUID
}

// Validate trims the fields of w and checks them, wrapping ErrInvalid. Each is
// written on a line of the playlist, so none may hold a line break.
func (w *Webradio) Validate() error {
	for _, v := range reflect.ValueOf(w).Elem().Fields() {
		if v.Kind() != reflect.String {
			continue
		}
		v.SetString(strings.TrimSpace(v.String()))
		if strings.ContainsFunc(v.String(), unicode.IsControl) {
			return fmt.Errorf("%w: fields must not hold control characters", ErrInvalid)
		}
	}
	switch {
	case w.Name == "":
		return fmt.Errorf("%w: name is required", ErrInvalid)
	case !IsWebURL(w.URL):
		return fmt.Errorf("%w: url must be an http or https URL", ErrInvalid)
	case w.Image != "" && !IsWebURL(w.Image):
		return fmt.Errorf("%w: image must be an http or https URL", ErrInvalid)
	case w.Homepage != "" && !IsWebURL(w.Homepage):
		return fmt.Errorf("%w: homepage must be an http or https URL", ErrInvalid)
	case w.Bitrate < 0:
		return fmt.Errorf("%w: bitrate must not be negative", ErrInvalid)
	}
	return nil
}

// IsWebURL tells whether s is an http or https URL.
func IsWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// Find is the position of the webradio id in list.
func Find(list []Webradio, id string) (int, error) {
	for i, w := range list {
		if w.ID() == id {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%s: %w", id, ErrUnknown)
}

// Add returns list with w at its end, unless its URL is in it.
func Add(list []Webradio, w Webradio) ([]Webradio, error) {
	if _, err := Find(list, w.ID()); err == nil {
		return nil, fmt.Errorf("%s: %w", w.URL, ErrExists)
	}
	return append(list[:len(list):len(list)], w), nil
}

// Update returns list with the webradio id replaced by w, which keeps its place
// and the lines of other clients.
func Update(list []Webradio, id string, w Webradio) ([]Webradio, error) {
	i, err := Find(list, id)
	if err != nil {
		return nil, err
	}
	if j, err := Find(list, w.ID()); err == nil && j != i {
		return nil, fmt.Errorf("%s: %w", w.URL, ErrExists)
	}
	w.other = list[i].other
	updated := slices.Clone(list)
	updated[i] = w
	return updated, nil
}

// Remove returns list without the webradio id.
func Remove(list []Webradio, id string) ([]Webradio, error) {
	i, err := Find(list, id)
	if err != nil {
		return nil, err
	}
	return slices.Delete(slices.Clone(list), i, i+1), nil
}
