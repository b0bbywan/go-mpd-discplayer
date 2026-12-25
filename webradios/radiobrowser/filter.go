package radiobrowser

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// filterPaths are the lists of values, by filter.
var filterPaths = map[webradios.Filter]string{
	webradios.FilterCountries: "/json/countries/",
	webradios.FilterLanguages: "/json/languages/",
	webradios.FilterGenres:    "/json/tags/",
}

type filterValue struct {
	Name         string `json:"name"`
	CountryCode  string `json:"iso_3166_1"` // of a country only
	StationCount int    `json:"stationcount"`
}

// FilterValues returns the values of f holding the name of q.
func (c *Client) FilterValues(
	ctx context.Context, f webradios.Filter, q webradios.FilterQuery,
) (values []webradios.FilterValue, more bool, err error) {
	path, ok := filterPaths[f]
	if !ok {
		return nil, false, fmt.Errorf("%s: %w", f, webradios.ErrUnknownFilter)
	}
	// The match is case-sensitive: languages and genres are in lower case, but
	// not the countries
	if f != webradios.FilterCountries {
		path += url.PathEscape(strings.ToLower(q.Name))
	}
	params := pageParams(q.Limit, q.Offset)
	params.Set("order", "stationcount")
	params.Set("reverse", "true")
	return getPage(ctx, c, path, params, q.Limit, filterValue.value)
}

// value converts v, false when it has no name.
func (v filterValue) value() (webradios.FilterValue, bool) {
	name := clean(v.Name)
	return webradios.FilterValue{Value: cmp.Or(v.CountryCode, name), Name: name, Webradios: v.StationCount}, name != ""
}
