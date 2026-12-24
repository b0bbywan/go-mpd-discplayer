package mpdplayer

import (
	"github.com/b0bbywan/go-disc-cuer/cdrom"
)

func getTrackCount(device string) (int, error) {
	toc, err := cdrom.Read(device)
	if err != nil {
		return 0, err
	}
	return toc.Last(), nil
}
