package mpdplayer

import (
	"github.com/b0bbywan/go-disc-cuer/cdrom"
)

// TrackCount reads the number of tracks from the TOC of the disc in device.
func TrackCount(device string) (int, error) {
	toc, err := cdrom.Read(device)
	if err != nil {
		return 0, err
	}
	return toc.Last(), nil
}
