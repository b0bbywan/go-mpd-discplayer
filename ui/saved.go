package ui

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// savedFirst puts the webradios of saved matching q before the ones of the first
// page found in directory. They are left out of every page, not to be there
// twice.
func (u *UI) savedFirst(ctx context.Context, directory string, q webradios.Query, saved, found []webradios.Webradio) []webradios.Webradio {
	matching := u.matchingSaved(ctx, directory, q, saved)
	var list []webradios.Webradio
	if q.Offset == 0 {
		list = append(list, matching...)
	}
	for _, w := range found {
		if !slices.ContainsFunc(matching, func(m webradios.Webradio) bool { return sameStation(m, w) }) {
			list = append(list, w)
		}
	}
	return list
}

// sameStation compares the ids of Radio Browser too: the URL of a station may
// have changed since it was saved.
func sameStation(a, b webradios.Webradio) bool {
	return a.URL == b.URL || a.RadioBrowserUUID != "" && a.RadioBrowserUUID == b.RadioBrowserUUID
}

// matchingSaved returns the webradios of saved matching q, in its order. They
// keep the one of the playlist for the popularity, which is not saved.
func (u *UI) matchingSaved(ctx context.Context, directory string, q webradios.Query, saved []webradios.Webradio) []webradios.Webradio {
	var matching []webradios.Webradio
	for _, w := range saved {
		if matches(w, q) {
			matching = append(matching, w)
		}
	}
	if q.CountryCode != "" && len(matching) > 0 {
		country, err := u.countryName(ctx, directory, q.CountryCode)
		if err != nil {
			log.Printf("[ui] warning: the webradios saved are not searched by country: %v", err)
			return nil
		}
		matching = slices.DeleteFunc(matching, func(w webradios.Webradio) bool {
			return country == "" || !strings.EqualFold(w.Country, country)
		})
	}
	switch q.Order {
	case webradios.OrderName:
		slices.SortStableFunc(matching, func(a, b webradios.Webradio) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	case webradios.OrderBitrate:
		slices.SortStableFunc(matching, func(a, b webradios.Webradio) int { return cmp.Compare(b.Bitrate, a.Bitrate) })
	}
	return matching
}

// matches tells whether w passes the filters of q, but for the country: a
// webradio is saved with its name, not its code.
func matches(w webradios.Webradio, q webradios.Query) bool {
	return containsFold(w.Name, q.Name) &&
		containsFold(w.Genre, q.Genre) &&
		containsFold(w.Language, q.Language) &&
		(q.Codec == "" || strings.EqualFold(w.Codec, q.Codec)) &&
		w.Bitrate >= q.BitrateMin
}

func containsFold(s, part string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(part))
}

// countryName is the name directory gives to the country code, "" for one it does
// not know. The names are asked once.
func (u *UI) countryName(ctx context.Context, directory, code string) (string, error) {
	u.countriesMu.Lock()
	names := u.countries[directory]
	u.countriesMu.Unlock()
	if names != nil {
		return names[code], nil
	}

	// Not under the lock: a slow directory would hold the other searches past
	// their context
	q, err := api.ParseFilterQuery(webradios.FilterCountries, "")
	if err != nil {
		return "", err
	}
	values, _, err := u.tuner.WebradioFilterValues(ctx, directory, webradios.FilterCountries, q)
	if err != nil {
		return "", err
	}
	names = make(map[string]string, len(values))
	for _, v := range values {
		names[v.Value] = v.Name
	}
	u.countriesMu.Lock()
	defer u.countriesMu.Unlock()
	u.countries[directory] = names
	return names[code], nil
}
