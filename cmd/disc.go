package cmd

import (
	"context"
	"fmt"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"
	"github.com/b0bbywan/go-disc-cuer/utils"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// readTrackCount reads the number of tracks from the TOC of the disc in drive.
var readTrackCount = utils.GetTrackCount

// playDisc plays the disc in drive. The disc stays resolving in the state
// until its CUE sheet is resolved, then is ready with its metadata, even when
// MPD fails to play it. A drive whose TOC cannot be read holds no audio disc:
// the state is left as it was. So is it when ctx ends before playback
// starts.
func (t *Tuner) playDisc(ctx context.Context, drive string) error {
	prev := t.State().Disc
	t.setDisc(&state.Disc{Device: drive, Status: state.Resolving})
	t.player.setDiscSpeed(drive)
	res, err := t.player.resolveDisc(ctx, drive)
	if err != nil {
		t.setDisc(prev)
		return err
	}
	// Built before playback starts: an unknown disc reads its TOC
	disc, err := newDisc(drive, res)
	if err != nil {
		t.setDisc(prev)
		return err
	}
	if err := ctx.Err(); err != nil {
		t.setDisc(prev)
		return fmt.Errorf("playing the disc in %s: %w", drive, err)
	}
	err = t.player.startDisc(drive, res)
	t.setDisc(disc)
	return err
}

// removeDisc forgets the disc removed from drive and clears its tracks. Any
// other drive, an empty one ejected for instance, is left alone: MPD plays a
// single disc, the one of the state.
func (t *Tuner) removeDisc(drive string) error {
	if disc := t.State().Disc; disc != nil && disc.Device != drive {
		return nil
	}
	t.setDisc(nil)
	return t.player.ClearDisc()
}

func (t *Tuner) setDisc(disc *state.Disc) {
	t.store.Update(func(st state.State) state.State {
		st.Disc = disc
		return st
	})
}

// newDisc is the ready disc in drive, resolved as res. An unresolved disc has
// only its number of tracks, read from its TOC, without titles; it fails with
// detect.ErrNoDisc when the TOC cannot be read.
func newDisc(drive string, res *cue.Result) (*state.Disc, error) {
	disc := &state.Disc{Device: drive, Status: state.Ready}
	if res == nil {
		n, err := readTrackCount(drive)
		if err != nil {
			return nil, fmt.Errorf("%s: %w: %w", drive, detect.ErrNoDisc, err)
		}
		disc.Tracks = make([]string, n)
		return disc, nil
	}
	disc.ID = res.ID
	setDiscInfo(disc, res.Info)
	return disc, nil
}

func setDiscInfo(disc *state.Disc, info *types.DiscInfo) {
	if info == nil {
		return
	}
	disc.Album = info.Title
	disc.Artist = info.Artist
	disc.Date = info.ReleaseDate
	disc.Genre = info.Genre
	disc.Tracks = info.Tracks
}
