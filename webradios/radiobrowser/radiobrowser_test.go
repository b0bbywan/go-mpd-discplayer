package radiobrowser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// newTestServer answers with handler, and returns its URL and the requests it
// got.
func newTestServer(t *testing.T, handler http.HandlerFunc) (string, func() []*http.Request) {
	t.Helper()
	var mu sync.Mutex
	var requests []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r)
		mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []*http.Request {
		mu.Lock()
		defer mu.Unlock()
		return requests
	}
}

// newTestClient returns a client of servers, and the number of lookups.
func newTestClient(servers ...string) (*Client, func() int) {
	c := New("mpd-discplayer/test")
	var lookups atomic.Int32
	c.lookup = func(context.Context) ([]string, error) {
		lookups.Add(1)
		return servers, nil
	}
	return c, func() int { return int(lookups.Load()) }
}

func answer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

// stations is an answer of n stations.
func stations(n int) string {
	list := make([]string, n)
	for i := range list {
		list[i] = fmt.Sprintf(`{"name": "Radio %d", "url_resolved": "http://radio.example/%d", "votes": 3, "geo_lat": null}`, i, i)
	}
	return "[" + strings.Join(list, ",") + "]"
}

func TestSearchRequest(t *testing.T) {
	tests := []struct {
		name  string
		query webradios.Query
		want  url.Values
	}{
		{
			"default", webradios.Query{Limit: 20},
			url.Values{"hidebroken": {"true"}, "offset": {"0"}, "limit": {"21"}, "order": {"clickcount"}, "reverse": {"true"}},
		},
		{
			"every filter",
			webradios.Query{
				Name: "fip & co", Genre: "jazz", CountryCode: "FR", Language: "french", Codec: "MP3",
				BitrateMin: 128, Order: webradios.OrderBitrate, Limit: 50, Offset: 100,
			},
			url.Values{
				"hidebroken": {"true"}, "offset": {"100"}, "limit": {"51"}, "order": {"bitrate"}, "reverse": {"true"},
				"name": {"fip & co"}, "tag": {"jazz"}, "countrycode": {"FR"}, "language": {"french"}, "codec": {"MP3"},
				"bitrateMin": {"128"},
			},
		},
		{
			"by name", webradios.Query{Limit: 1, Order: webradios.OrderName},
			url.Values{"hidebroken": {"true"}, "offset": {"0"}, "limit": {"2"}, "order": {"name"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newTestServer(t, answer("[]"))
			c, _ := newTestClient(server)
			found, more, err := c.Search(t.Context(), tt.query)
			if err != nil || more || len(found) != 0 {
				t.Errorf("Search() = %+v, %v, %v, want nothing", found, more, err)
			}
			got := requests()
			if len(got) != 1 {
				t.Fatalf("%d requests, want 1", len(got))
			}
			if got[0].URL.Path != "/json/stations/search" || !reflect.DeepEqual(got[0].URL.Query(), tt.want) {
				t.Errorf("request = %s, want %v", got[0].URL, tt.want)
			}
			if ua := got[0].UserAgent(); ua != "mpd-discplayer/test" {
				t.Errorf("User-Agent = %q", ua)
			}
		})
	}
}

func TestSearchPages(t *testing.T) {
	for _, tt := range []struct {
		found, want int
		more        bool
	}{{0, 0, false}, {2, 2, false}, {3, 3, false}, {4, 3, true}, {50, 3, true}} {
		server, _ := newTestServer(t, answer(stations(tt.found)))
		c, _ := newTestClient(server)
		found, more, err := c.Search(t.Context(), webradios.Query{Limit: 3})
		if err != nil || len(found) != tt.want || more != tt.more {
			t.Errorf("%d found: %d webradios, more = %v, %v, want %d, %v", tt.found, len(found), more, err, tt.want, tt.more)
		}
	}
}

func TestStationWebradio(t *testing.T) {
	const uuid = "bd561f63-26fa-4bd1-b986-aa5025d7870b"
	tests := []struct {
		name    string
		station station
		want    webradios.Webradio
		ok      bool
	}{
		{
			"every field",
			station{
				UUID: uuid, Name: " FIP\n", URL: "http://radio.example/fip.m3u", URLResolved: "http://radio.example/fip",
				Homepage: "https://radio.example/", Favicon: "https://radio.example/logo.png", Tags: "jazz,,world music",
				Country: "France", State: "Paris", Language: "french,english", Codec: "MP3", Bitrate: 128,
			},
			webradios.Webradio{
				URL: "http://radio.example/fip", Name: "FIP", Genre: "jazz, world music", Image: "https://radio.example/logo.png",
				Homepage: "https://radio.example/", Country: "France", Region: "Paris", Language: "french, english",
				Codec: "MP3", Bitrate: 128, RadioBrowserUUID: uuid,
			},
			true,
		},
		{
			"cleaned",
			station{Name: "A\tB", URL: "http://a/", Homepage: "a.example", Favicon: "data:image/png;base64,AA", Codec: "UNKNOWN", Bitrate: -1},
			webradios.Webradio{URL: "http://a/", Name: "A B"},
			true,
		},
		{"no name", station{Name: "\n", URL: "http://a/"}, webradios.Webradio{}, false},
		{"no web URL", station{Name: "A", URL: "mms://a/"}, webradios.Webradio{}, false},
		{"control character in the URL", station{Name: "A", URL: "http://a/\u0085b"}, webradios.Webradio{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.station.webradio()
			if ok != tt.ok || ok && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("webradio() = %+v, %v, want %+v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

// A webradio left out does not end the list: more tells about the stations.
func TestSearchLeavesOut(t *testing.T) {
	server, _ := newTestServer(t, answer(`[{"name": "", "url": "http://a/"}, {"name": "B", "url": "http://b/"}, {"name": "C", "url": "http://c/"}]`))
	c, _ := newTestClient(server)
	found, more, err := c.Search(t.Context(), webradios.Query{Limit: 2})
	if err != nil || len(found) != 1 || found[0].Name != "B" || !more {
		t.Errorf("Search() = %+v, %v, %v, want B and more", found, more, err)
	}
}

func TestSearchTriesNextServer(t *testing.T) {
	failures := map[string]http.HandlerFunc{
		"server error": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) },
		"not JSON":     answer("<html>"),
		"not a list":   answer(`{"ok": false}`),
		"cut short":    answer(`[{"name": "A", "url": "http://a/"}`),
		"too large":    answer(`[{"name": "` + strings.Repeat("a", maxBodySize) + `"}]`),
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			failing, failed := newTestServer(t, failure)
			working, worked := newTestServer(t, answer(stations(1)))
			c, lookups := newTestClient(failing, working)
			for range 2 {
				found, _, err := c.Search(t.Context(), webradios.Query{Limit: 5})
				if err != nil || len(found) != 1 || found[0].Name != "Radio 0" {
					t.Fatalf("Search() = %+v, %v", found, err)
				}
			}
			// The second search starts with the server that works
			if len(failed()) != 1 || len(worked()) != 2 || lookups() != 1 {
				t.Errorf("requests = %d and %d, %d lookups, want 1 and 2, 1 lookup", len(failed()), len(worked()), lookups())
			}
		})
	}
}

func TestSearchRefused(t *testing.T) {
	refuse := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	first, firstRequests := newTestServer(t, refuse)
	second, secondRequests := newTestServer(t, refuse)
	c, _ := newTestClient(first, second)
	if _, _, err := c.Search(t.Context(), webradios.Query{Limit: 5}); !errors.Is(err, webradios.ErrUnavailable) {
		t.Errorf("Search() error = %v, want ErrUnavailable", err)
	}
	if len(firstRequests()) != 1 || len(secondRequests()) != 0 {
		t.Errorf("requests = %d and %d, want 1 and 0", len(firstRequests()), len(secondRequests()))
	}
}

func TestServersLookup(t *testing.T) {
	server, _ := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	c, lookups := newTestClient(server)
	for want := 1; want <= 2; want++ {
		if _, _, err := c.Search(t.Context(), webradios.Query{Limit: 5}); !errors.Is(err, webradios.ErrUnavailable) {
			t.Errorf("Search() error = %v, want ErrUnavailable", err)
		}
		// Once every server has failed, they are looked up again
		if lookups() != want {
			t.Errorf("lookups = %d, want %d", lookups(), want)
		}
	}

	working, _ := newTestServer(t, answer("[]"))
	c, lookups = newTestClient(working)
	for _, age := range []time.Duration{0, 0, 2 * serversTTL} {
		c.lookedUp = c.lookedUp.Add(-age)
		if _, _, err := c.Search(t.Context(), webradios.Query{Limit: 5}); err != nil {
			t.Fatal(err)
		}
	}
	if lookups() != 2 {
		t.Errorf("lookups = %d, want 2: the first one, then once the servers are old", lookups())
	}

	c.servers = nil
	for name, lookup := range map[string]func(context.Context) ([]string, error){
		"fails": func(context.Context) ([]string, error) { return nil, errors.New("no DNS") },
		"empty": func(context.Context) ([]string, error) { return nil, nil },
	} {
		c.lookup = lookup
		if _, _, err := c.Search(t.Context(), webradios.Query{Limit: 5}); !errors.Is(err, webradios.ErrUnavailable) {
			t.Errorf("lookup %s: Search() error = %v, want ErrUnavailable", name, err)
		}
	}
}

func TestReportPlay(t *testing.T) {
	const uuid = "bd561f63-26fa-4bd1-b986-aa5025d7870b"
	server, requests := newTestServer(t, answer(`{"ok": "true"}`))
	c, lookups := newTestClient(server)
	// Written in the playlist by another client, or not from Radio Browser
	for _, id := range []string{"", "nope", "../stations", uuid + "/x"} {
		if err := c.ReportPlay(t.Context(), webradios.Webradio{URL: "http://a/", RadioBrowserUUID: id}); err != nil {
			t.Errorf("ReportPlay(%q) error = %v", id, err)
		}
	}
	if len(requests()) != 0 || lookups() != 0 {
		t.Errorf("%d requests and %d lookups without a valid id, want none", len(requests()), lookups())
	}

	if err := c.ReportPlay(t.Context(), webradios.Webradio{URL: "http://a/", RadioBrowserUUID: uuid}); err != nil {
		t.Errorf("ReportPlay() error = %v", err)
	}
	if got := requests(); len(got) != 1 || got[0].URL.Path != "/json/url/"+uuid || got[0].UserAgent() != "mpd-discplayer/test" {
		t.Errorf("requests = %v, want one click", got)
	}

	failing, _ := newTestServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	c, _ = newTestClient(failing)
	if err := c.ReportPlay(t.Context(), webradios.Webradio{RadioBrowserUUID: uuid}); !errors.Is(err, webradios.ErrUnavailable) {
		t.Errorf("ReportPlay() error = %v, want ErrUnavailable", err)
	}
}

// A search ends with its context, without asking another server, and one over
// the limit waits for its turn.
func TestSearchContext(t *testing.T) {
	started := make(chan struct{}, maxSearches)
	blocking, _ := newTestServer(t, func(_ http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	})
	other, otherRequests := newTestServer(t, answer("[]"))
	c, _ := newTestClient(blocking, other)

	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, maxSearches)
	for range maxSearches {
		go func() {
			_, _, err := c.Search(ctx, webradios.Query{Limit: 5})
			ended <- err
		}()
	}
	for range maxSearches {
		<-started
	}

	waiting, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if _, _, err := c.Search(waiting, webradios.Query{Limit: 5}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("search over the limit: error = %v, want context.DeadlineExceeded", err)
	}

	cancel()
	for range maxSearches {
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Errorf("Search() error = %v, want context.Canceled", err)
		}
	}
	if len(otherRequests()) != 0 {
		t.Errorf("%d requests to the other server, want none", len(otherRequests()))
	}
	c.servers = []string{other}
	if _, _, err := c.Search(t.Context(), webradios.Query{Limit: 5}); err != nil {
		t.Errorf("search after the others: error = %v, their turns were not given back", err)
	}
}

// The largest page is read with a small part of the answer in memory.
func BenchmarkReadPage(b *testing.B) {
	s := map[string]any{
		"name": "Radio", "url": "http://radio.example/", "url_resolved": "http://radio.example/", "tags": "jazz,world music",
		"unread": strings.Repeat("x", 1000),
	}
	list := make([]any, 101)
	for i := range list {
		list[i] = s
	}
	body, err := json.Marshal(list)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := readPage(bytes.NewReader(body), 100, station.webradio); err != nil {
			b.Fatal(err)
		}
	}
}
