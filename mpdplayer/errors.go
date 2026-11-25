package mpdplayer

import (
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/fhs/gompd/v2/mpd"
)

// ErrMPD is returned when MPD cannot be reached or fails a command.
var ErrMPD = errors.New("mpd error")

// ErrUnknownMount is returned for a name that is not a USB storage mounted in MPD.
var ErrUnknownMount = errors.New("no USB storage mounted in MPD with this name")

// isConnError reports whether err comes from the connection to MPD rather
// than from MPD answering a command: the socket was closed, reset or broke.
func isConnError(err error) bool {
	var opErr *net.OpError
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &opErr)
}

// markMPDError wraps err with ErrMPD when MPD failed it. Other errors, from
// the drive for instance, are returned as they are.
func markMPDError(err error) error {
	var mpdErr mpd.Error
	if errors.As(err, &mpdErr) {
		return fmt.Errorf("%w: %w", ErrMPD, err)
	}
	return err
}
