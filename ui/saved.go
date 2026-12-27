package ui

import (
	"context"
	"log"
	"slices"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// savedFirst puts the webradios of saved matching q before the ones of the first
// page found in directory. They are left out of every page, not to be there
// twice.
func (u *UI) savedFirst(ctx context.Context, directory string, q webradios.Query, saved, found []webradios.Webradio) []webradios.Webradio {
	matching, err := q.Match(saved, func(code string) (string, error) { return u.countryName(ctx, directory, code) })
	if err != nil {
		log.Printf("[ui] warning: the webradios saved are not searched by country: %v", err)
	}
	var list []webradios.Webradio
	if q.Offset == 0 {
		list = append(list, matching...)
	}
	for _, w := range found {
		if !slices.ContainsFunc(matching, w.SameStation) {
			list = append(list, w)
		}
	}
	return list
}

// countryName is the name directory gives to the country code, "" for one it does
// not know. The names are asked once.
func (u *UI) countryName(ctx context.Context, directory, code string) (string, error) {
	u.countriesMu.Lock()
	names := u.countries[directory]
	u.countriesMu.Unlock()
	if len(names) > 0 {
		return names[code], nil
	}

	// Not under the lock: a slow directory would hold the other searches past
	// their context
	values, _, err := u.tuner.WebradioFilterValues(ctx, directory, webradios.FilterCountries, webradios.FilterQuery{Limit: webradios.AllCountries})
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
