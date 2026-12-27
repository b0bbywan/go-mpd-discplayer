package ui

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// searchFilter is a filter of the search form, whose values are listed under its
// button.
type searchFilter struct {
	Filter webradios.Filter
	Param  string // of the search
	Label  string
}

// searchFilters are in the order of the page.
var searchFilters = []searchFilter{
	{webradios.FilterCountries, "countrycode", "Country"},
	{webradios.FilterLanguages, "language", "Language"},
	{webradios.FilterGenres, "genre", "Genre"},
}

// resultsView is a page of the webradios found. Next is the URL of the next one,
// "" for the last one.
type resultsView struct {
	Webradios []resultView
	Savable   bool // the webradios can be saved
	Empty     bool // nothing is found
	Next      string
}

type resultView struct {
	webradioView
	JSON string // to save it, or play it
	// SavedIDs are the ids it can be saved with: its own one, and the one of its
	// station already saved with another URL. SavedID is the current one, ""
	// when it is not saved.
	SavedIDs []string
	SavedID  string
}

func newResultView(st state.State, w webradios.Webradio) (resultView, error) {
	data, err := json.Marshal(w)
	if err != nil {
		return resultView{}, err
	}
	v := resultView{webradioView: newWebradioView(w, st.Playback), JSON: string(data), SavedIDs: []string{w.ID()}}
	if _, err := webradios.Find(st.Webradios, w.ID()); err == nil {
		v.SavedID = w.ID()
	} else if i := slices.IndexFunc(st.Webradios, w.SameStation); i >= 0 {
		v.SavedID = st.Webradios[i].ID()
		v.SavedIDs = append(v.SavedIDs, v.SavedID)
	}
	return v, nil
}

func newResultsView(st state.State, found []webradios.Webradio, offset int, next string) (resultsView, error) {
	v := resultsView{
		Savable: st.Webradios != nil,
		Empty:   len(found) == 0 && offset == 0 && next == "",
		Next:    next,
	}
	for _, w := range found {
		result, err := newResultView(st, w)
		if err != nil {
			return v, err
		}
		v.Webradios = append(v.Webradios, result)
	}
	return v, nil
}

// filterValuesView is a page of the values of a filter, Next as in resultsView.
type filterValuesView struct {
	Values []webradios.FilterValue
	Next   string
}

// search answers with a page of the webradios found, to add to the ones before.
func (u *UI) search(w http.ResponseWriter, r *http.Request) {
	q, err := api.ParseSearch(r.URL.RawQuery)
	if err != nil {
		api.WriteError(w, err)
		return
	}
	directory := r.PathValue("directory")
	found, more, err := u.tuner.SearchWebradios(r.Context(), directory, q)
	if err != nil {
		api.WriteError(w, err)
		return
	}
	st := u.tuner.State()
	found = u.savedFirst(r.Context(), directory, q, st.Webradios, found)
	view, err := newResultsView(st, found, q.Offset, nextPage(r, q.Limit, q.Offset, more))
	if err != nil {
		api.WriteError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "results", view)
}

// filterValues answers with a page of the values of a filter.
func (u *UI) filterValues(w http.ResponseWriter, r *http.Request) {
	filter := webradios.Filter(r.PathValue("filter"))
	q, err := api.ParseFilterQuery(filter, r.URL.RawQuery)
	if err != nil {
		api.WriteError(w, err)
		return
	}
	values, more, err := u.tuner.WebradioFilterValues(r.Context(), r.PathValue("directory"), filter, q)
	if err != nil {
		api.WriteError(w, err)
		return
	}
	// They hardly change, and are asked again on each visit
	w.Header().Set("Cache-Control", "private, max-age=3600")
	render(w, "filter-values", filterValuesView{values, nextPage(r, q.Limit, q.Offset, more)})
}

// nextPage is the URL of the page after the one r asks for, relative to the base
// of the page, "" without more.
func nextPage(r *http.Request, limit, offset int, more bool) string {
	if !more {
		return ""
	}
	params := r.URL.Query()
	params.Set("offset", strconv.Itoa(offset+limit))
	return strings.TrimPrefix(r.URL.EscapedPath(), "/") + "?" + params.Encode()
}
