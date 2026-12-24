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
)

// errInvalidSearch is returned for a search with a wrong parameter.
var errInvalidSearch = errors.New("invalid search")

var countryCodePattern = regexp.MustCompile(`^[A-Z]{2}$`)

// searchResponse is a page of the webradios found. Each has the id it would be
// saved with, and can be posted as is to save it. NextOffset is the offset of the
// next page, null for the last one.
type searchResponse struct {
	Webradios  []webradioResponse `json:"webradios"`
	Limit      int                `json:"limit"`
	Offset     int                `json:"offset"`
	NextOffset *int               `json:"next_offset"`
}

func (s *Server) registerSearchRoute(p Player) {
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
			writeJSON(w, newSearchResponse(q, found, more))
		},
	)
}

// parseSearch reads the parameters of a search. An unknown one is refused: a
// filter mistyped would otherwise answer with every webradio.
func parseSearch(rawQuery string) (webradios.Query, error) {
	q := webradios.Query{Order: webradios.OrderPopularity, Limit: defaultSearchLimit}
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return q, fmt.Errorf("%w: %w", errInvalidSearch, err)
	}
	for key, values := range params {
		if len(values) > 1 {
			return q, fmt.Errorf("%w: %s is given several times", errInvalidSearch, key)
		}
		value := strings.TrimSpace(values[0])
		if value == "" {
			continue // a field left empty in a form
		}
		var err error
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
			err = errors.New("unknown parameter")
		}
		if err != nil {
			return q, fmt.Errorf("%w: %s: %w", errInvalidSearch, key, err)
		}
	}
	return q, nil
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

func newSearchResponse(q webradios.Query, found []webradios.Webradio, more bool) searchResponse {
	res := searchResponse{Webradios: newWebradiosResponse(found), Limit: q.Limit, Offset: q.Offset}
	if more {
		next := q.Offset + q.Limit
		res.NextOffset = &next
	}
	return res
}
