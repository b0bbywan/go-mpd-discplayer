package radiobrowser

import (
	"context"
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
	return getPage(ctx, c, "/json/stations/search", searchParams(q), q.Limit, station.webradio)
}

func searchParams(q webradios.Query) url.Values {
	params := pageParams(q.Limit, q.Offset)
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
