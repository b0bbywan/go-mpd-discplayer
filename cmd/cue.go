package cmd

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"
	"github.com/b0bbywan/go-disc-cuer/utils"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
)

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

// errNoCueCache is the error of the cached sheets and covers without cuer.
var errNoCueCache = fmt.Errorf("no cue cache: %w", fs.ErrNotExist)

// DiscCover returns the path of the cached cover of the disc id. The error
// wraps fs.ErrNotExist when there is none.
func (p *Player) DiscCover(id string) (string, error) {
	if p.Cuer == nil {
		return "", errNoCueCache
	}
	path := p.Cuer.CoverPath(id)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("cover of %s: %w", id, err)
	}
	return path, nil
}

// CoverModTime is the modification time of the cached cover of the disc id,
// zero without one.
func (p *Player) CoverModTime(id string) time.Time {
	path, err := p.DiscCover(id)
	if err != nil {
		return time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// CachedDisc reads the metadata of the cached sheet of the disc id, without
// reading the drive.
func (p *Player) CachedDisc(id string) (*types.DiscInfo, error) {
	if p.Cuer == nil {
		return nil, errNoCueCache
	}
	return p.Cuer.Cached(id)
}

// QueuedDisc reads the disc in the queue of MPD.
func (p *Player) QueuedDisc() (mpdplayer.QueuedDisc, error) {
	return p.Client.QueuedDisc()
}

// QueuedDiscID is the id of the disc whose cached sheet MPD loaded qd from, ""
// when it is unknown or not a sheet of the cache.
func (p *Player) QueuedDiscID(qd mpdplayer.QueuedDisc) string {
	if p.Cuer == nil || qd.CuePath == "" {
		return ""
	}
	id := filepath.Base(filepath.Dir(qd.CuePath))
	if !slices.Contains(p.Client.CueURIs(p.Cuer.CuePath(id)), qd.CuePath) {
		return ""
	}
	return id
}
