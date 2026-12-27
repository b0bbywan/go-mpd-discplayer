package webradios

import (
	"cmp"
	"slices"
	"strings"
)

// Match returns the webradios of list a directory would find for q, whatever its
// page. They keep the order of list for the popularity, which is not saved.
//
// A webradio is saved with the name of its country: countryName gives the one of
// a code, "" for an unknown one. It is only called when a webradio passes the
// other filters.
func (q Query) Match(list []Webradio, countryName func(code string) (string, error)) ([]Webradio, error) {
	var matching []Webradio
	for _, w := range list {
		if q.matchesButCountry(w) {
			matching = append(matching, w)
		}
	}
	if q.CountryCode != "" && len(matching) > 0 {
		country, err := countryName(q.CountryCode)
		if err != nil {
			return nil, err
		}
		matching = slices.DeleteFunc(matching, func(w Webradio) bool {
			return country == "" || !strings.EqualFold(w.Country, country)
		})
	}
	switch q.Order {
	case OrderName:
		slices.SortStableFunc(matching, func(a, b Webradio) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
	case OrderBitrate:
		slices.SortStableFunc(matching, func(a, b Webradio) int { return cmp.Compare(b.Bitrate, a.Bitrate) })
	}
	return matching, nil
}

func (q Query) matchesButCountry(w Webradio) bool {
	return containsFold(w.Name, q.Name) &&
		containsFold(w.Genre, q.Genre) &&
		containsFold(w.Language, q.Language) &&
		(q.Codec == "" || strings.EqualFold(w.Codec, q.Codec)) &&
		w.Bitrate >= q.BitrateMin
}

func containsFold(s, part string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(part))
}
