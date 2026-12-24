package radiobrowser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func pageParams(limit, offset int) url.Values {
	return url.Values{
		"hidebroken": {"true"},
		"offset":     {strconv.Itoa(offset)},
		// No total is given: one more than the page tells whether others follow
		"limit": {strconv.Itoa(limit + 1)},
	}
}

// getPage asks for a page of path, and converts its items, left out when convert
// returns false. It waits for its turn, up to the timeout, when too many are
// asked.
func getPage[T, V any](
	ctx context.Context, c *Client, path string, params url.Values, limit int, convert func(T) (V, bool),
) (page []V, more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	select {
	case c.searches <- struct{}{}:
		defer func() { <-c.searches }()
	case <-ctx.Done():
		return nil, false, fmt.Errorf("radio browser: %w: too many searches: %w", webradios.ErrUnavailable, ctx.Err())
	}

	err = c.get(ctx, path, params, func(r io.Reader) error {
		var err error
		page, more, err = readPage(r, limit, convert)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return page, more, nil
}

// readPage reads the items one at a time: most of their fields are dropped, so
// the whole answer is never held in memory.
func readPage[T, V any](r io.Reader, limit int, convert func(T) (V, bool)) (page []V, more bool, err error) {
	dec := json.NewDecoder(r)
	if token, err := dec.Token(); err != nil {
		return nil, false, fmt.Errorf("invalid answer: %w", err)
	} else if token != json.Delim('[') {
		return nil, false, errors.New("invalid answer: not a list")
	}
	for n := 0; dec.More(); n++ {
		if n == limit {
			return page, true, nil
		}
		var item T
		if err := dec.Decode(&item); err != nil {
			return nil, false, fmt.Errorf("invalid answer: %w", err)
		}
		if v, ok := convert(item); ok {
			page = append(page, v)
		}
	}
	// dec.More is false too for an answer cut short
	if _, err := dec.Token(); err != nil {
		return nil, false, fmt.Errorf("invalid answer: %w", err)
	}
	return page, false, nil
}
