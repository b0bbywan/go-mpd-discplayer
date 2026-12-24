package player

import (
	"context"
	"log"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// DefaultMusicFolder is the music folder when neither the config nor MPD tells
// it.
const DefaultMusicFolder = "/var/lib/mpd/music"

// Client is the part of the MPD client the player drives.
type Client interface {
	StartDiscPlayback(ctx context.Context, device, cuePath string) error
	StartUSBPlayback(ctx context.Context, label string) error
	StartPlayback(uri string) error
	StartPlaylistEntry(name string, pos int) error
	Play() error
	Pause() error
	Next() error
	Previous() error
	Stop() error
	StopIfPlaying(prefixes ...string) error
	StopAndRemove(prefixes ...string) error
	DiscPrefixes() []string
	CueURIs(cuePath string) []string
	USBMounts() ([]mpdplayer.Mount, error)
	Status() (mpdplayer.Status, error)
	Playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error)
	Watch(ctx context.Context, w mpdplayer.Watch)
	QueuedDisc() (mpdplayer.QueuedDisc, error)
	SongCover(uri string) ([]byte, error)
	GetFolders(configured mpdplayer.Folders) (mpdplayer.Folders, error)
	Unmount(label string) error
	UpdateDB(uri string) error
	Disconnect()
}

// Cuer writes the CUE sheet of a disc and reads its metadata.
type Cuer interface {
	Resolve(ctx context.Context, opts cue.Options) (*cue.Result, error)
	// Cached reads the metadata of the cached sheet of the disc id, without
	// reading the drive.
	Cached(id string) (*types.DiscInfo, error)
	// CuePath and CoverPath are the paths of the cached sheet and cover of
	// the disc id.
	CuePath(id string) string
	CoverPath(id string) string
}

// Mounter exposes USB devices to MPD.
type Mounter interface {
	Mount(ctx context.Context, device *udev.Device) (string, error)
	Unmount(device *udev.Device) (string, error)
}

// Config is what a Player works with.
type Config struct {
	Client    Client
	Notifier  *notifications.Notifier // nil to play no sound
	DiscSpeed int
	Folders   mpdplayer.Folders // "" for one MPD has to tell

	// Directories are the webradio directories to search, by name
	Directories map[string]webradios.Directory

	// TrackCount reads the number of tracks from the TOC of the disc in drive,
	// nil for mpdplayer.TrackCount.
	TrackCount func(drive string) (int, error)

	// NewCuer and NewMounter build the cuer and the mounter of a music folder,
	// once SetupFolders knows it. NewCuer returns nil when its config is
	// invalid: discs then play without metadata.
	NewCuer    func(library string) Cuer
	NewMounter func(library string) (Mounter, error)
}

// New returns the Player of cfg, without calling MPD: it may not be started
// yet.
func New(cfg Config) *Player {
	if cfg.TrackCount == nil {
		cfg.TrackCount = mpdplayer.TrackCount
	}
	return &Player{
		client:      cfg.Client,
		notifier:    cfg.Notifier,
		discSpeed:   cfg.DiscSpeed,
		directories: cfg.Directories,
		folders:     cfg.Folders,
		trackCount:  cfg.TrackCount,
		newCuer:     cfg.NewCuer,
		newMounter:  cfg.NewMounter,
	}
}

// SetupFolders readies the player to work in the folders of MPD: the discs get
// their metadata and the webradios their playlist, and USB devices can be
// mounted. It fails with mpdplayer.ErrMPD while MPD cannot be reached.
func (p *Player) SetupFolders() error {
	folders, err := p.client.GetFolders(p.folders)
	if err != nil {
		return err
	}
	if folders.Music == "" {
		folders.Music = DefaultMusicFolder
		log.Printf("warning: music directory of MPD unknown, using %s", folders.Music)
	}
	mounter, err := p.newMounter(folders.Music)
	if err != nil {
		return err
	}
	p.mounter = mounter
	p.cuer = p.newCuer(folders.Music)
	p.webradios = webradioFile(folders.Playlists)
	return nil
}

// webradioFile is the webradio playlist of the MPD playlist folder dir, ""
// when dir is unknown.
func webradioFile(dir string) webradios.File {
	if dir == "" {
		return ""
	}
	return webradios.NewFile(dir)
}
