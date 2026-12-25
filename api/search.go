package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

const (
	defaultSearchLimit = 20
	maxSearchLimit     = 100

	// allCountries is more than there are: their list is always whole
	allCountries = 300
)

// errInvalidSearch is returned for a search with a wrong parameter.
var errInvalidSearch = errors.New("invalid search")

// errUnknownParameter is returned for a parameter that is not one of the search:
// a filter mistyped would otherwise answer with everything.
var errUnknownParameter = errors.New("unknown parameter")

var countryCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)

// pageResponse is the place of a page. NextOffset is the offset of the next one,
// null for the last one.
type pageResponse struct {
	Limit      int  `json:"limit"`
	Offset     int  `json:"offset"`
	NextOffset *int `json:"next_offset"`
}

func newPageResponse(limit, offset int, more bool) pageResponse {
	res := pageResponse{Limit: limit, Offset: offset}
	if more {
		next := offset + limit
		res.NextOffset = &next
	}
	return res
}

// searchResponse is a page of the webradios found. Each has the id it would be
// saved with, and can be posted as is to save it.
type searchResponse struct {
	Webradios []webradioResponse `json:"webradios"`
	pageResponse
}

type filterValuesResponse struct {
	Values []webradios.FilterValue `json:"values"`
	pageResponse
}

func (s *Server) registerSearchRoutes(p Player) {
	s.mux.HandleFunc(
		"GET /webradios/{directory}",
		func(w http.ResponseWriter, r *http.Request) {
			q, err := parseSearch(r.URL.RawQuery)
			if err != nil {
				writeError(w, err)
				return
			}
			found, more, err := p.SearchWebradios(r.Context(), r.PathValue("directory"), q)
			if err != nil {
				writeError(w, err)
				return
			}
			writeJSON(w, searchResponse{newWebradiosResponse(found), newPageResponse(q.Limit, q.Offset, more)})
		},
	)
	s.mux.HandleFunc(
		"GET /webradios/{directory}/{filter}",
		func(w http.ResponseWriter, r *http.Request) {
			filter := webradios.Filter(r.PathValue("filter"))
			q, err := parseFilterQuery(filter, r.URL.RawQuery)
			if err != nil {
				writeError(w, err)
				return
			}
			values, more, err := p.WebradioFilterValues(r.Context(), r.PathValue("directory"), filter, q)
			if err != nil {
				writeError(w, err)
				return
			}
			if values == nil {
				values = []webradios.FilterValue{} // an empty list rather than null
			}
			writeJSON(w, filterValuesResponse{values, newPageResponse(q.Limit, q.Offset, more)})
		},
	)
}

// parseSearch reads the parameters of a search.
func parseSearch(rawQuery string) (webradios.Query, error) {
	q := webradios.Query{Order: webradios.OrderPopularity, Limit: defaultSearchLimit}
	err := parseParams(rawQuery, func(key, value string) (err error) {
		switch key {
		case "name":
			q.Name = value
		case "genre":
			q.Genre = value
		case "countrycode":
			q.CountryCode = strings.ToUpper(value)
			if !countryCodePattern.MatchString(q.CountryCode) {
				err = errors.New("must have two letters")
			}
		case "language":
			q.Language = value
		case "codec":
			q.Codec = value
		case "bitrate_min":
			q.BitrateMin, err = parseInt(value, 0, 0)
		case "order":
			q.Order = webradios.Order(value)
			switch q.Order {
			case webradios.OrderPopularity, webradios.OrderBitrate, webradios.OrderName:
			default:
				err = errors.New("must be popularity, bitrate or name")
			}
		case "limit":
			q.Limit, err = parseInt(value, 1, maxSearchLimit)
		case "offset":
			q.Offset, err = parseInt(value, 0, 0)
		default:
			err = errUnknownParameter
		}
		return err
	})
	return q, err
}

// parseFilterQuery reads the parameters of the values of filter. The countries
// have none.
func parseFilterQuery(filter webradios.Filter, rawQuery string) (webradios.FilterQuery, error) {
	q := webradios.FilterQuery{Limit: defaultSearchLimit}
	if filter == webradios.FilterCountries {
		q.Limit = allCountries
	}
	err := parseParams(rawQuery, func(key, value string) (err error) {
		if filter == webradios.FilterCountries {
			return errUnknownParameter
		}
		switch key {
		case "name":
			q.Name = value
		case "limit":
			q.Limit, err = parseInt(value, 1, maxSearchLimit)
		case "offset":
			q.Offset, err = parseInt(value, 0, 0)
		default:
			err = errUnknownParameter
		}
		return err
	})
	return q, err
}

// parseParams calls set with each parameter of rawQuery that has a value: a field
// left empty in a form is sent too. It wraps errInvalidSearch.
func parseParams(rawQuery string, set func(key, value string) error) error {
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("%w: %w", errInvalidSearch, err)
	}
	for key, values := range params {
		if len(values) > 1 {
			return fmt.Errorf("%w: %s is given several times", errInvalidSearch, key)
		}
		value := strings.TrimSpace(values[0])
		if value == "" {
			continue
		}
		if err := set(key, value); err != nil {
			return fmt.Errorf("%w: %s: %w", errInvalidSearch, key, err)
		}
	}
	return nil
}

// maxSearchInt keeps the numbers, and an offset plus a limit, in an int of a
// 32-bit machine.
const maxSearchInt = 1 << 30

// parseInt reads a number from low to high, 0 for no limit of its own.
func parseInt(s string, low, high int) (int, error) {
	if high == 0 {
		high = maxSearchInt
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("must be a number from %d to %d", low, high)
	}
	return n, nil
}
