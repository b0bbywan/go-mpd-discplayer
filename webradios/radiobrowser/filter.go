package radiobrowser

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// filterPaths are the lists of values, by filter.
var filterPaths = map[webradios.Filter]string{
	webradios.FilterCountries: "/json/countries/",
	webradios.FilterLanguages: "/json/languages/",
	webradios.FilterGenres:    "/json/tags/",
}

var countryCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)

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
	convert := filterValue.value
	if f == webradios.FilterCountries {
		convert = filterValue.country
	}
	return getPage(ctx, c, path, params, q.Limit, convert)
}

// value converts v, false when it has no name.
func (v filterValue) value() (webradios.FilterValue, bool) {
	name := clean(v.Name)
	return webradios.FilterValue{Value: name, Name: name, Webradios: v.StationCount}, name != ""
}

// country converts v as value does, false too without a valid code: it could not
// be searched.
func (v filterValue) country() (webradios.FilterValue, bool) {
	value, ok := v.value()
	value.Value = v.CountryCode
	return value, ok && countryCodePattern.MatchString(v.CountryCode)
}
