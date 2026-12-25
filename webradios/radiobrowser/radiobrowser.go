// Package radiobrowser searches the webradios of https://www.radio-browser.info.
// It follows what https://api.radio-browser.info/howto asks of its clients.
package radiobrowser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// Name is the name of the directory.
const Name = "radiobrowser"

const (
	requestTimeout = 10 * time.Second // servers tried included
	serverTimeout  = 5 * time.Second
	serversTTL     = time.Hour

	// maxBodySize is well over the largest page: a webradio takes about 1.3 kB
	maxBodySize = 1 << 20
	maxSearches = 2
)

// Client is a client of Radio Browser. It keeps no answer: the servers have a
// cache of their own.
type Client struct {
	http      *http.Client
	userAgent string
	lookup    func(ctx context.Context) ([]string, error) // the base URLs of the servers
	searches  chan struct{}                               // holds one item per search under way

	mu       sync.Mutex
	servers  []string // the first one is asked first
	lookedUp time.Time
}

var (
	_ webradios.Directory    = (*Client)(nil)
	_ webradios.PlayReporter = (*Client)(nil)
)

// New returns a client telling the servers it is userAgent, as "name/version".
func New(userAgent string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 1
	transport.IdleConnTimeout = 30 * time.Second
	return &Client{
		http:      &http.Client{Transport: transport},
		userAgent: userAgent,
		lookup:    lookupServers,
		searches:  make(chan struct{}, maxSearches),
	}
}

// lookupServers asks the DNS for the servers, which come and go. LookupSRV
// shuffles them, which spreads the clients over them.
func lookupServers(ctx context.Context) ([]string, error) {
	_, records, err := net.DefaultResolver.LookupSRV(ctx, "api", "tcp", "radio-browser.info")
	if err != nil {
		return nil, err
	}
	servers := make([]string, 0, len(records))
	for _, r := range records {
		servers = append(servers, fmt.Sprintf("https://%s:%d", strings.TrimSuffix(r.Target, "."), r.Port))
	}
	return servers, nil
}

func (c *Client) currentServers(ctx context.Context) ([]string, error) {
	c.mu.Lock()
	servers, fresh := c.servers, time.Since(c.lookedUp) < serversTTL
	c.mu.Unlock()
	if len(servers) > 0 && fresh {
		return servers, nil
	}
	// Not under the lock: a slow DNS would hold the others past their context
	servers, err := c.lookup(ctx)
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return nil, errors.New("no server found")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.servers, c.lookedUp = servers, time.Now()
	return servers, nil
}

// demote puts a server that failed after the others.
func (c *Client) demote(server string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i := slices.Index(c.servers, server); i >= 0 {
		// A copy: a request under way reads the list
		c.servers = append(slices.Delete(slices.Clone(c.servers), i, i+1), server)
	}
}

// forgetServers makes the next request look the servers up again.
func (c *Client) forgetServers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.servers = nil
}

// errRefused is a request the server refuses, as another one would.
var errRefused = errors.New("request refused")

// get requests path from the first server that answers, and reads its answer
// with read, called again for the next server when it fails.
func (c *Client) get(ctx context.Context, path string, query url.Values, read func(io.Reader) error) error {
	servers, err := c.currentServers(ctx)
	if err != nil {
		return fmt.Errorf("radio browser: %w: %w", webradios.ErrUnavailable, err)
	}
	for _, server := range servers {
		err = c.getFrom(ctx, server+path+"?"+query.Encode(), read)
		if err == nil {
			return nil
		}
		if errors.Is(err, errRefused) || ctx.Err() != nil {
			return fmt.Errorf("radio browser: %w: %w", webradios.ErrUnavailable, err)
		}
		c.demote(server)
	}
	c.forgetServers()
	return fmt.Errorf("radio browser: %w: %w", webradios.ErrUnavailable, err)
}

func (c *Client) getFrom(ctx context.Context, url string, read func(io.Reader) error) error {
	ctx, cancel := context.WithTimeout(ctx, serverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return fmt.Errorf("%w: %s", errRefused, resp.Status)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("unexpected answer: %s", resp.Status)
	}
	return read(io.LimitReader(resp.Body, maxBodySize))
}
