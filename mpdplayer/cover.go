package mpdplayer

import (
	"errors"
	"fmt"
	"log"
	"net/textproto"

	"github.com/fhs/gompd/v2/mpd"
)

// coverChunkSize is how much of a cover MPD sends at once. Its default, 8 KB,
// makes a cover of a few MB take hundreds of round trips.
const coverChunkSize = 1 << 20

// ErrNoCover is returned for a song without cover.
var ErrNoCover = errors.New("no cover")

// SongCover reads the cover of the song at uri: the picture embedded in the
// file, or else the image MPD finds in its folder. It uses a connection of its
// own: on the shared one, the other actions would wait for a large cover.
func (rc *ReconnectingMPDClient) SongCover(uri string) ([]byte, error) {
	client, err := mpd.Dial(rc.mpcConfig.Type, rc.mpcConfig.Address)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to connect: %w", ErrMPD, err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			log.Printf("warning: failed to close the MPD cover connection: %v", err)
		}
	}()
	// MPD before 0.22.4 does not know it: the cover comes in small chunks
	var mpdErr mpd.Error
	if err := client.Command("binarylimit %d", coverChunkSize).OK(); err != nil && !errors.As(err, &mpdErr) {
		return nil, fmt.Errorf("%w: failed to set the binary limit: %w", ErrMPD, err)
	}
	for _, read := range []func(string) ([]byte, error){client.ReadPicture, client.AlbumArt} {
		cover, err := read(uri)
		if err != nil && !isNoCover(err) {
			return nil, fmt.Errorf("%w: failed to read the cover of %s: %w", ErrMPD, uri, err)
		}
		if len(cover) > 0 {
			return cover, nil
		}
	}
	return nil, fmt.Errorf("%s: %w", uri, ErrNoCover)
}

// isNoCover reports whether err tells that the song has no cover, or that MPD
// is too old to look for one. For a song without embedded picture MPD answers
// an empty success, which gompd takes for a protocol error.
func isNoCover(err error) bool {
	var protocolErr textproto.ProtocolError
	if errors.As(err, &protocolErr) {
		return true
	}
	var mpdErr mpd.Error
	return errors.As(err, &mpdErr) && (mpdErr.Code == mpd.ErrorNoExist || mpdErr.Code == mpd.ErrorUnknown)
}
