package webradios

import (
	"context"
	"errors"
)

var (
	// ErrUnknownDirectory is returned for a name that is not one of a directory.
	ErrUnknownDirectory = errors.New("no webradio directory with this name")
	// ErrUnavailable is returned when a directory cannot be reached, or fails
	// the request.
	ErrUnavailable = errors.New("webradio directory unavailable")
)

// Directory is a list of webradios to search.
type Directory interface {
	// Search returns a page of the webradios found, ready to be saved, and
	// whether others come after it. The page may hold less than the limit of q
	// while they do: a webradio that could not be saved is left out. It wraps
	// ErrUnavailable when the directory cannot answer.
	Search(ctx context.Context, q Query) (found []Webradio, more bool, err error)
}

// PlayReporter is a Directory that asks to be told of the webradios played.
type PlayReporter interface {
	// ReportPlay does nothing for a webradio that is not from the directory,
	// which the directory tells from its own fields.
	ReportPlay(ctx context.Context, w Webradio) error
}

// Order is how the webradios found are sorted.
type Order string

const (
	OrderPopularity Order = "popularity" // the most listened first
	OrderBitrate    Order = "bitrate"    // the highest first
	OrderName       Order = "name"
)

// Query tells the webradios to search. A zero filter is not applied.
type Query struct {
	Name        string // part of the name
	Genre       string // part of a genre
	CountryCode string // ISO 3166-1 alpha-2
	Language    string // part of the name of a language, in English
	Codec       string
	BitrateMin  int // kbit/s
	Order       Order
	Limit       int
	Offset      int
}
