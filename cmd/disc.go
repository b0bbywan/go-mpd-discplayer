package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/b0bbywan/go-disc-cuer/cdrom"
	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"
	"github.com/b0bbywan/go-disc-cuer/utils"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// readTrackCount reads the number of tracks from the TOC of the disc in drive.
var readTrackCount = func(drive string) (int, error) {
	toc, err := cdrom.Read(drive)
	if err != nil {
		return 0, err
	}
	return toc.Last(), nil
}

// cueCache resolves CUE sheets with go-disc-cuer and reads back the cached
// ones from its cache location.
type cueCache struct {
	*cue.Generator
	location string
}

func (c cueCache) Cached(id string) (*types.DiscInfo, error) {
	return cue.Read(c.CuePath(id))
}

func (c cueCache) CuePath(id string) string {
	return utils.CachePlaylistPath(c.location, id)
}

func (c cueCache) CoverPath(id string) string {
	return utils.CacheCoverArtPath(c.location, id)
}

// DiscCover returns the path of the cached cover of the disc id. The error
// wraps fs.ErrNotExist when there is none.
func (p *Player) DiscCover(id string) (string, error) {
	if p.Cuer == nil {
		return "", fmt.Errorf("no cue cache: %w", fs.ErrNotExist)
	}
	path := p.Cuer.CoverPath(id)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("cover of %s: %w", id, err)
	}
	return path, nil
}

// coverModTime is the modification time of the cached cover of the disc id,
// zero without one.
func (p *Player) coverModTime(id string) time.Time {
	if p.Cuer == nil {
		return time.Time{}
	}
	info, err := os.Stat(p.Cuer.CoverPath(id))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// playDisc plays the disc in drive. The disc stays resolving in the state
// until its CUE sheet is resolved, then is ready with its metadata, even when
// MPD fails to play it. A drive whose TOC cannot be read holds no audio disc:
// the state is left as it was. So is it when ctx ends before playback
// starts. An action taking over the playback meanwhile only keeps it from
// starting: the disc is still resolved and kept.
func (t *Tuner) playDisc(ctx context.Context, drive string) error {
	// Before the lock: the action may come while another disc is being resolved
	play := t.plays.context(ctx, drive)
	t.discMu.Lock()
	defer t.discMu.Unlock()
	// ctx may have ended while another disc was being resolved
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("playing the disc in %s: %w", drive, err)
	}
	prev := t.State().Disc
	t.store.SetDisc(&state.Disc{Device: drive, Status: state.Resolving})
	t.player.setDiscSpeed(drive)
	res, err := t.player.resolveDisc(ctx, drive)
	if err != nil {
		t.store.SetDisc(prev)
		return err
	}
	// Built before playback starts: an unknown disc reads its TOC
	disc, err := newDisc(drive, res)
	if err != nil {
		t.store.SetDisc(prev)
		return err
	}
	if err := ctx.Err(); err != nil {
		t.store.SetDisc(prev)
		return fmt.Errorf("playing the disc in %s: %w", drive, err)
	}
	err = t.player.startDisc(play, drive, res)
	t.keepDisc(disc)
	return err
}

// presentDisc keeps the disc found in drive at startup, without starting
// playback. A disc playing is read from the MPD queue, not to interrupt it by
// reading its TOC; any other is resolved, reading its TOC. So is the disc
// while MPD cannot be reached: it plays nothing then.
func (t *Tuner) presentDisc(ctx context.Context, drive string) error {
	t.discMu.Lock()
	defer t.discMu.Unlock()
	pb, err := t.player.playback(nil)
	if err != nil {
		log.Printf("warning: failed to read the playback, reading the disc in %s: %v", drive, err)
	} else if pb.Source == mpdplayer.SourceDisc && (pb.State == "play" || pb.State == "pause") {
		t.keepDisc(t.queuedDisc(drive))
		return nil
	}
	res, err := t.player.resolveDisc(ctx, drive)
	if err != nil {
		return err
	}
	disc, err := newDisc(drive, res)
	if err != nil {
		return err
	}
	t.keepDisc(disc)
	return nil
}

// queuedDisc is the disc in drive as MPD has it in the queue. It is the disc
// of a cached sheet when the queue holds its tracks: the sheet MPD last
// loaded, or else the one of the disc file, MPD before 0.24 not telling the
// sheet it loaded. Otherwise it is read from the tags of the tracks, without
// id.
func (t *Tuner) queuedDisc(drive string) *state.Disc {
	disc := &state.Disc{Device: drive, Status: state.Ready}
	qd, err := t.player.Client.QueuedDisc()
	if err != nil {
		log.Printf("warning: failed to read the disc in the queue: %v", err)
		return disc
	}
	for _, id := range t.queuedDiscIDs(drive, qd) {
		if cached := t.cachedDisc(id, drive, qd.Tracks); cached != nil {
			return cached
		}
	}
	disc.Album = qd.Album
	disc.Artist = qd.Artist
	disc.Date = qd.Date
	disc.Genre = qd.Genre
	disc.Tracks = qd.Tracks
	return disc
}

// queuedDiscIDs are the ids of the cached sheets the queue may have been
// loaded from: the one MPD last loaded, then the one of the disc file in
// drive.
func (t *Tuner) queuedDiscIDs(drive string, qd mpdplayer.QueuedDisc) []string {
	if t.player.Cuer == nil {
		return nil
	}
	var ids []string
	if qd.CuePath != "" {
		id := filepath.Base(filepath.Dir(qd.CuePath))
		if slices.Contains(t.player.Client.CueURIs(t.player.Cuer.CuePath(id)), qd.CuePath) {
			ids = append(ids, id)
		}
	}
	if t.discFile == "" {
		return ids
	}
	saved, err := t.discFile.Load()
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		log.Printf("warning: %v", err)
	case saved.Device == drive && !slices.Contains(ids, saved.ID):
		ids = append(ids, saved.ID)
	}
	return ids
}

// cachedDisc is the ready disc id in drive, with the metadata of its cached
// sheet, when the titles of the sheet are tracks, the titles in the queue: the
// queue holds that sheet. It is nil otherwise: an unknown disc played from its
// CDDA tracks has no titles.
func (t *Tuner) cachedDisc(id, drive string, tracks []string) *state.Disc {
	info, err := t.player.Cuer.Cached(id)
	if err != nil {
		log.Printf("warning: failed to read the cached sheet of %s: %v", id, err)
		return nil
	}
	if !slices.Equal(info.Tracks, tracks) {
		return nil
	}
	disc := &state.Disc{ID: id, Device: drive, Status: state.Ready}
	setDiscInfo(disc, info)
	return disc
}

// keepDisc sets disc in the state, along with its cover, and in the disc
// file. A disc without id, unknown to the metadata sources, is not kept
// across restarts.
func (t *Tuner) keepDisc(disc *state.Disc) {
	if disc.ID != "" {
		withCover := *disc
		withCover.CoverModTime = t.player.coverModTime(disc.ID)
		disc = &withCover
	}
	t.store.SetDisc(disc)
	if t.discFile == "" {
		return
	}
	var err error
	if disc.ID == "" {
		err = t.discFile.Remove()
	} else {
		err = t.discFile.Save(state.SavedDisc{ID: disc.ID, Device: disc.Device})
	}
	if err != nil {
		log.Printf("warning: %v", err)
	}
}

// removeDisc forgets the disc removed from drive and clears its tracks. Any
// other drive, an empty one ejected for instance, is left alone: MPD plays a
// single disc, the one of the state.
func (t *Tuner) removeDisc(drive string) error {
	t.discMu.Lock()
	defer t.discMu.Unlock()
	if disc := t.State().Disc; disc != nil && disc.Device != drive {
		return nil
	}
	t.store.SetDisc(nil)
	if t.discFile != "" {
		if err := t.discFile.Remove(); err != nil {
			log.Printf("warning: %v", err)
		}
	}
	return t.player.ClearDisc()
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
