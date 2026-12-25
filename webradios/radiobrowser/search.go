package radiobrowser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// station is a webradio of Radio Browser, without the fields left unread.
type station struct {
	UUID        string `json:"stationuuid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	URLResolved string `json:"url_resolved"`
	Homepage    string `json:"homepage"`
	Favicon     string `json:"favicon"`
	Tags        string `json:"tags"`
	Country     string `json:"country"`
	State       string `json:"state"`
	Language    string `json:"language"`
	Codec       string `json:"codec"`
	Bitrate     int    `json:"bitrate"`
}

// Search returns the webradios found by q, the ones known as broken left out.
func (c *Client) Search(ctx context.Context, q webradios.Query) (found []webradios.Webradio, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	select {
	case c.searches <- struct{}{}:
		defer func() { <-c.searches }()
	case <-ctx.Done():
		return nil, false, fmt.Errorf("radio browser: %w: too many searches: %w", webradios.ErrUnavailable, ctx.Err())
	}

	err = c.get(ctx, "/json/stations/search", searchParams(q), func(r io.Reader) error {
		var err error
		found, more, err = readPage(r, q.Limit)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return found, more, nil
}

func searchParams(q webradios.Query) url.Values {
	params := url.Values{
		"hidebroken": {"true"},
		"offset":     {strconv.Itoa(q.Offset)},
		// No total is given: one more than the page tells whether others follow
		"limit": {strconv.Itoa(q.Limit + 1)},
	}
	for key, value := range map[string]string{
		"name": q.Name, "tag": q.Genre, "countrycode": q.CountryCode, "language": q.Language, "codec": q.Codec,
	} {
		if value != "" {
			params.Set(key, value)
		}
	}
	if q.BitrateMin > 0 {
		params.Set("bitrateMin", strconv.Itoa(q.BitrateMin))
	}
	switch q.Order {
	case webradios.OrderName:
		params.Set("order", "name")
	case webradios.OrderBitrate:
		params.Set("order", "bitrate")
		params.Set("reverse", "true")
	default:
		params.Set("order", "clickcount")
		params.Set("reverse", "true")
	}
	return params
}

// readPage reads the stations one at a time: most of their fields are dropped,
// so the whole answer is never held in memory.
func readPage(r io.Reader, limit int) (found []webradios.Webradio, more bool, err error) {
	dec := json.NewDecoder(r)
	if token, err := dec.Token(); err != nil {
		return nil, false, fmt.Errorf("invalid answer: %w", err)
	} else if token != json.Delim('[') {
		return nil, false, errors.New("invalid answer: not a list")
	}
	for n := 0; dec.More(); n++ {
		if n == limit {
			return found, true, nil
		}
		var s station
		if err := dec.Decode(&s); err != nil {
			return nil, false, fmt.Errorf("invalid answer: %w", err)
		}
		if w, ok := s.webradio(); ok {
			found = append(found, w)
		}
	}
	// dec.More is false too for an answer cut short
	if _, err := dec.Token(); err != nil {
		return nil, false, fmt.Errorf("invalid answer: %w", err)
	}
	return found, false, nil
}

// webradio converts the station, false when it could not be saved: it has no name
// or no web URL.
func (s station) webradio() (webradios.Webradio, bool) {
	w := webradios.Webradio{
		// The URL alone may be a playlist, which MPD does not play as a song
		URL:              webURL(s.URLResolved),
		Name:             clean(s.Name),
		Genre:            cleanList(s.Tags),
		Image:            webURL(s.Favicon),
		Homepage:         webURL(s.Homepage),
		Country:          clean(s.Country),
		Region:           clean(s.State),
		Language:         cleanList(s.Language),
		Codec:            clean(s.Codec),
		Bitrate:          max(s.Bitrate, 0),
		RadioBrowserUUID: clean(s.UUID),
	}
	if w.URL == "" {
		w.URL = webURL(s.URL)
	}
	if w.Codec == "UNKNOWN" {
		w.Codec = ""
	}
	valid := w.Validate() == nil
	return w, valid
}

// clean replaces the control characters of s, which no webradio may hold.
func clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

// cleanList spaces out the items of the comma-separated list s.
func cleanList(s string) string {
	var items []string
	for item := range strings.SplitSeq(s, ",") {
		if item = clean(item); item != "" {
			items = append(items, item)
		}
	}
	return strings.Join(items, ", ")
}

// webURL is s, "" unless it is an http or https URL.
func webURL(s string) string {
	s = strings.TrimSpace(s)
	if !webradios.IsWebURL(s) {
		return ""
	}
	return s
}
