package player

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/b0bbywan/go-disc-cuer/config"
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

// NewCuer returns the Cuer of go-disc-cuer with cfg.
func NewCuer(cfg *config.Config) Cuer {
	return cueCache{Generator: cue.New(cfg), location: cfg.CacheLocation}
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
	if p.cuer == nil {
		return "", errNoCueCache
	}
	path := p.cuer.CoverPath(id)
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
	if p.cuer == nil {
		return nil, errNoCueCache
	}
	return p.cuer.Cached(id)
}

// QueuedDisc reads the disc in the queue of MPD.
func (p *Player) QueuedDisc() (mpdplayer.QueuedDisc, error) {
	return p.client.QueuedDisc()
}

// QueuedDiscID is the id of the disc whose cached sheet MPD loaded qd from, ""
// when it is unknown or not a sheet of the cache.
func (p *Player) QueuedDiscID(qd mpdplayer.QueuedDisc) string {
	if p.cuer == nil || qd.CuePath == "" {
		return ""
	}
	id := filepath.Base(filepath.Dir(qd.CuePath))
	if !slices.Contains(p.client.CueURIs(p.cuer.CuePath(id)), qd.CuePath) {
		return ""
	}
	return id
}
