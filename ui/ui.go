// Package ui is the web page of the player: rendered from its state, kept up to
// date over SSE, its buttons calling the routes of the web API.
package ui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// pingInterval is how often an idle stream is written to, so that one whose
// client is gone ends.
const pingInterval = 15 * time.Second

// Tuner is the stateful player the page shows.
type Tuner interface {
	State() state.State
	Subscribe() *state.Subscriber // the changes of State

	WebradioDirectories() []string // the names of the directories to search

	// As in api.Tuner
	SearchWebradios(ctx context.Context, directory string, q webradios.Query) (found []webradios.Webradio, more bool, err error)
	WebradioFilterValues(ctx context.Context, directory string, f webradios.Filter, q webradios.FilterQuery) (values []webradios.FilterValue, more bool, err error)
}

// Router is where the routes are registered, next to the ones of the web API.
type Router interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// UI serves the page.
type UI struct {
	tuner Tuner

	countriesMu sync.Mutex
	countries   map[string]map[string]string // names by code, by directory
}

func New(tuner Tuner) *UI {
	return &UI{tuner: tuner, countries: map[string]map[string]string{}}
}

// RegisterRoutes registers the page at the root: the URLs of the web API, the
// ones of the covers included, are relative to it.
func (u *UI) RegisterRoutes(r Router) {
	r.HandleFunc("GET /{$}", u.page)
	r.HandleFunc("GET /events", u.events)
	r.HandleFunc("GET /search/{directory}", u.search)
	r.HandleFunc("GET /search/{directory}/{filter}", u.filterValues)
	r.HandleFunc("GET /static/{name}", serveStatic)
}

// section is a part of the page, rendered again by the events it depends on.
// Its name is also the one of its template and of its SSE event.
type section struct {
	name   string
	events []state.Event
	view   func(state.State) any
}

// sections are in the order of the page.
var sections = []section{
	// The disc gives its cover to the song playing from it, and a webradio its
	// name and logo
	{"player", []state.Event{state.PlaybackChanged, state.DiscChanged, state.WebradiosChanged},
		func(st state.State) any { return newPlayerView(st, time.Now()) }},
	// The disc and the USB storages tell whether they are playing
	{"disc", []state.Event{state.DiscChanged, state.PlaybackChanged},
		func(st state.State) any { return newDiscView(st) }},
	{"mounts", []state.Event{state.MountsChanged, state.PlaybackChanged},
		func(st state.State) any { return newMountsView(st) }},
	{"webradios", []state.Event{state.WebradiosChanged, state.PlaybackChanged},
		func(st state.State) any { return newWebradiosView(st) }},
}

// changedBy tells whether s depends on one of events.
func (s section) changedBy(events map[state.Event]bool) bool {
	for _, e := range s.events {
		if events[e] {
			return true
		}
	}
	return false
}

type pageView struct {
	Base     string
	Hostname string
	Sections map[string]any // view of each section, by name

	Directory string // of the webradios to search, "" without one
	Filters   []searchFilter
	Orders    []webradios.Order
}

func (u *UI) page(w http.ResponseWriter, r *http.Request) {
	st := u.tuner.State()
	view := pageView{Base: basePath(r), Sections: map[string]any{}, Filters: searchFilters, Orders: webradios.Orders}
	view.Hostname, _ = os.Hostname()
	if directories := u.tuner.WebradioDirectories(); len(directories) > 0 {
		view.Directory = directories[0]
	}
	for _, s := range sections {
		view.Sections[s.name] = s.view(st)
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "page", view)
}

// render answers with the template name.
func render(w http.ResponseWriter, name string, view any) {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, view); err != nil {
		log.Printf("[ui] failed to render %s: %v", name, err)
		http.Error(w, "failed to render "+name, http.StatusInternalServerError) // drops Cache-Control
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// events streams the sections as HTML: all of them on connection, for what
// changed before, then the ones each change of the state concerns.
func (u *UI) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")

	// Before the first sections, not to miss a change made meanwhile
	sub := u.tuner.Subscribe()
	defer sub.Close()
	if err := u.send(w, sections); err != nil {
		return
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case <-sub.Wake():
			events := sub.Take()
			var changed []section
			for _, s := range sections {
				if s.changedBy(events) {
					changed = append(changed, s)
				}
			}
			err = u.send(w, changed)
		case <-ping.C:
			if _, err = fmt.Fprint(w, ": ping\n\n"); err == nil {
				err = http.NewResponseController(w).Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// send writes an SSE event for each of changed, rendered from the current
// state. It fails when the client is gone.
func (u *UI) send(w http.ResponseWriter, changed []section) error {
	st := u.tuner.State()
	for _, s := range changed {
		var buf bytes.Buffer
		if err := templates.ExecuteTemplate(&buf, s.name, s.view(st)); err != nil {
			log.Printf("[ui] failed to render %s: %v", s.name, err)
			continue
		}
		if err := writeEvent(w, s.name, buf.String()); err != nil {
			return err
		}
	}
	return http.NewResponseController(w).Flush()
}

// sseLines splits the data of an event as EventSource does: it also ends a line
// at "\r", which html/template leaves in the text it renders.
var sseLines = strings.NewReplacer("\r\n", "\ndata: ", "\r", "\ndata: ", "\n", "\ndata: ")

// writeEvent writes an SSE event, each line of data in its own field.
func writeEvent(w io.Writer, name, data string) error {
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, sseLines.Replace(strings.TrimSpace(data)))
	return err
}
