package cmd

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jochenvg/go-udev"
	"github.com/spf13/viper"

	"github.com/b0bbywan/go-disc-cuer/cdrom"
	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

const AppName = "mpd-discplayer"

var AppVersion = "dev"

// playerClient is the part of the MPD client the player drives.
type playerClient interface {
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

// cueResolver writes the CUE sheet of a disc and reads its metadata.
type cueResolver interface {
	Resolve(ctx context.Context, opts cue.Options) (*cue.Result, error)
	// Cached reads the metadata of the cached sheet of the disc id, without
	// reading the drive.
	Cached(id string) (*types.DiscInfo, error)
	// CuePath and CoverPath are the paths of the cached sheet and cover of
	// the disc id.
	CuePath(id string) string
	CoverPath(id string) string
}

// deviceMounter exposes USB devices to MPD.
type deviceMounter interface {
	Mount(ctx context.Context, device *udev.Device) (string, error)
	Unmount(device *udev.Device) (string, error)
}

// Player drives MPD and the drives. It keeps nothing between two calls: the
// CLI uses it alone, the daemon through the Tuner.
type Player struct {
	cancel    context.CancelFunc
	discSpeed int
	Client    playerClient
	Notifier  *notifications.Notifier
	scheduler *scheduler

	// Set once by SetupFolders. The daemon calls it while the web API runs:
	// the Tuner reads them only once it is ready.
	Cuer      cueResolver // nil when the cuer config is invalid, discs then play without metadata
	Mounter   deviceMounter
	Webradios webradios.File // "" while the playlist folder of MPD is unknown

	folders    mpdplayer.Folders // the configured ones, "" for one MPD has to tell
	newCuer    func(library string) cueResolver
	newMounter func(library string) (deviceMounter, error)
}

// NewPlayer reads the config, without calling MPD: it may not be started yet.
func NewPlayer(ctx context.Context, cancel context.CancelFunc) (*Player, error) {
	viper.SetDefault("MPDConnection.Type", "tcp")
	viper.SetDefault("MPDConnection.Address", "127.0.0.1:6600")
	viper.SetDefault("MPDConnection.ReconnectWait", 30)
	viper.SetDefault("MPDLibraryFolder", defaultMpdFolder)
	viper.SetDefault("MPDPlaylistFolder", "")
	viper.SetDefault("MPDCueSubfolder", ".disc-cuer")
	viper.SetDefault("MPDUSBSubfolder", ".udisks")
	viper.SetDefault("DiscSpeed", 12)
	viper.SetDefault("SoundsLocation", filepath.Join("/usr/local/share/", AppName))
	viper.SetDefault("AudioBackend", "pulse")
	viper.SetDefault("PulseServer", "")
	viper.SetDefault("MountConfig", "mpd")
	viper.SetDefault("Schedule", make(map[string]string))

	// Load from configuration file, environment variables, and CLI flags
	viper.SetConfigName("config")                       // name of config file (without extension)
	viper.SetConfigType("yaml")                         // config file format
	viper.AddConfigPath(filepath.Join("/etc", AppName)) // Global configuration path
	if home, err := os.UserHomeDir(); err == nil {
		viper.AddConfigPath(filepath.Join(home, ".config", AppName)) // User config path
	}

	// Environment variable support
	viper.SetEnvPrefix(strings.ReplaceAll(AppName, "-", "_")) // environment variables start with MPD_PLAYER
	viper.AutomaticEnv()

	err := viper.ReadInConfig()
	if err != nil {
		// File not found is acceptable, only raise errors for other issues
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
	}
	mpdConnection, err := mpdplayer.NewMPDConnection(
		viper.GetString("MPDConnection.Type"),
		viper.GetString("MPDConnection.Address"),
		time.Duration(viper.GetInt("MPDConnection.ReconnectWait")*int(time.Second)),
		viper.GetString("MPDCueSubfolder"),
	)
	if err != nil {
		return nil, fmt.Errorf("error validating MPD connection: %w", err)
	}
	mpdClient := mpdplayer.NewReconnectingMPDClient(ctx, mpdConnection)
	newMounter, err := mounterBuilder(mpdClient)
	if err != nil {
		return nil, err
	}

	notificationConfig := notifications.NewNotificationConfig(
		viper.GetString("AudioBackend"),
		viper.GetString("PulseServer"),
		viper.GetString("SoundsLocation"),
	)
	notifier := notifications.NewNotifier(notificationConfig)

	schedules := newSchedulerUris(mpdClient, notifier, viper.GetStringMapString("Schedule"))
	scheduler := newScheduler(schedules)

	return &Player{
		cancel:     cancel,
		discSpeed:  viper.GetInt("DiscSpeed"),
		Client:     mpdClient,
		Notifier:   notifier,
		scheduler:  scheduler,
		folders:    configuredFolders(),
		newCuer:    cuerBuilder(),
		newMounter: newMounter,
	}, nil
}

func (p *Player) Close() {
	p.cancel()
	if p.Client != nil {
		p.Client.Disconnect()
	}
	if p.Notifier != nil {
		p.Notifier.Close()
	}
	if p.scheduler != nil {
		p.scheduler.Close()
	}
}

// PlayDisc replaces the queue with the disc in drive and starts playback.
// An empty drive stands for the drive holding an audio disc.
func (p *Player) PlayDisc(ctx context.Context, drive string) error {
	drive, err := AudioDiscDrive(drive)
	if err != nil {
		return err
	}
	p.SetDiscSpeed(drive)
	res, err := p.ResolveDisc(ctx, drive)
	if err != nil {
		return err
	}
	return p.StartDisc(ctx, drive, res)
}

// AudioDiscDrive is drive, or the drive holding an audio disc when empty.
func AudioDiscDrive(drive string) (string, error) {
	if drive != "" {
		return drive, nil
	}
	return detect.FindAudioDisc()
}

// SetDiscSpeed sets the configured speed on drive. A failure is only logged:
// the disc plays all the same.
func (p *Player) SetDiscSpeed(drive string) {
	if err := cdrom.SetSpeed(drive, p.discSpeed); err != nil {
		log.Printf("warning: failed to set disc speed on %s: %v", drive, err)
	}
}

// ResolveDisc resolves the CUE sheet of the disc in drive, reading its TOC.
// It returns nil when the disc cannot be resolved, the disc then playing
// without metadata. It fails only when ctx has ended: the disc may be a known
// one.
func (p *Player) ResolveDisc(ctx context.Context, drive string) (*cue.Result, error) {
	if p.Cuer == nil {
		return nil, nil
	}
	res, err := p.Cuer.Resolve(ctx, cue.Options{Device: drive})
	if err == nil {
		return res, nil
	}
	// ctx tells, not err: an HTTP timeout matches context.DeadlineExceeded too
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("resolving the disc in %s: %w", drive, ctxErr)
	}
	log.Printf("warning: failed to resolve the CUE sheet of %s: %v", drive, err)
	return nil, nil
}

// StartDisc replaces the queue with the disc in drive and starts playback,
// from the CUE sheet of res when there is one. Nothing is done once ctx has
// ended.
func (p *Player) StartDisc(ctx context.Context, drive string, res *cue.Result) error {
	cuePath := ""
	if res != nil {
		cuePath = res.CuePath
	}
	if err := p.Client.StartDiscPlayback(ctx, drive, cuePath); err != nil {
		return fmt.Errorf("error adding tracks: %w", err)
	}
	return nil
}

// PlayStream replaces the queue with url, a webradio for instance, and starts playback.
func (p *Player) PlayStream(url string) error {
	if err := p.Client.StartPlayback(url); err != nil {
		return fmt.Errorf("error playing %s: %w", url, err)
	}
	return nil
}

// PlayWebradio replaces the queue with the webradio at pos in the webradio
// playlist, and starts playback.
func (p *Player) PlayWebradio(pos int) error {
	if err := p.Client.StartPlaylistEntry(webradios.Playlist, pos); err != nil {
		return fmt.Errorf("error playing the webradio %d: %w", pos+1, err)
	}
	return nil
}

// ReadWebradios reads the webradio playlist. It fails with
// webradios.ErrNoFolder while the playlist folder of MPD is unknown.
func (p *Player) ReadWebradios() ([]webradios.Webradio, error) {
	if p.Webradios == "" {
		return nil, webradios.ErrNoFolder
	}
	return p.Webradios.Read()
}

// WriteWebradios replaces the webradio playlist with list, failing as
// ReadWebradios does.
func (p *Player) WriteWebradios(list []webradios.Webradio) error {
	if p.Webradios == "" {
		return webradios.ErrNoFolder
	}
	return p.Webradios.Write(list)
}

// Play resumes playback, or starts the queue again after a stop.
func (p *Player) Play() error {
	if err := p.Client.Play(); err != nil {
		return fmt.Errorf("error starting playback: %w", err)
	}
	return nil
}

// Pause pauses playback, whatever is playing.
func (p *Player) Pause() error {
	if err := p.Client.Pause(); err != nil {
		return fmt.Errorf("error pausing playback: %w", err)
	}
	return nil
}

// Next plays the next song of the queue.
func (p *Player) Next() error {
	if err := p.Client.Next(); err != nil {
		return fmt.Errorf("error playing the next song: %w", err)
	}
	return nil
}

// Previous plays the previous song of the queue.
func (p *Player) Previous() error {
	if err := p.Client.Previous(); err != nil {
		return fmt.Errorf("error playing the previous song: %w", err)
	}
	return nil
}

// Stop stops playback, whatever is playing. The queue is left untouched.
func (p *Player) Stop() error {
	if err := p.Client.Stop(); err != nil {
		return fmt.Errorf("error stopping playback: %w", err)
	}
	return nil
}

// StopDisc stops playback when a disc track is playing. The queue is left untouched.
func (p *Player) StopDisc() error {
	if err := p.Client.StopIfPlaying(p.Client.DiscPrefixes()...); err != nil {
		return fmt.Errorf("error stopping disc playback: %w", err)
	}
	return nil
}

// ClearDisc stops playback when a disc track is playing, then removes the
// disc tracks from the queue.
func (p *Player) ClearDisc() error {
	if err := p.Client.StopAndRemove(p.Client.DiscPrefixes()...); err != nil {
		return fmt.Errorf("error clearing disc tracks: %w", err)
	}
	return nil
}

// Mounts lists the USB storages mounted in MPD. The list is empty with the
// symlink mount method, where MPD mounts nothing.
func (p *Player) Mounts() ([]mpdplayer.Mount, error) {
	mounts, err := p.Client.USBMounts()
	if err != nil {
		return nil, fmt.Errorf("error listing mounts: %w", err)
	}
	return mounts, nil
}

// Status reads the playback state and the USB storages mounted in MPD.
func (p *Player) Status() (mpdplayer.Status, error) {
	status, err := p.Client.Status()
	if err != nil {
		return mpdplayer.Status{}, fmt.Errorf("error reading status: %w", err)
	}
	return status, nil
}

// Watch tells w of the changes of MPD until ctx is done.
func (p *Player) Watch(ctx context.Context, w mpdplayer.Watch) {
	p.Client.Watch(ctx, w)
}

// Playback reads the playback state, the songs of mounts coming from a USB
// storage.
func (p *Player) Playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error) {
	pb, err := p.Client.Playback(mounts)
	if err != nil {
		return mpdplayer.Playback{}, fmt.Errorf("error reading status: %w", err)
	}
	return pb, nil
}

// SongCover reads the cover of the song at uri in MPD.
func (p *Player) SongCover(uri string) ([]byte, error) {
	cover, err := p.Client.SongCover(uri)
	if err != nil {
		return nil, fmt.Errorf("error reading cover: %w", err)
	}
	return cover, nil
}

// MountUSB exposes device to MPD and returns the name of the mount, its path in
// the library.
func (p *Player) MountUSB(ctx context.Context, device *udev.Device) (string, error) {
	return p.Mounter.Mount(ctx, device)
}

// UnmountUSB takes device, which was unplugged, away from MPD and returns the
// name its mount had.
func (p *Player) UnmountUSB(device *udev.Device) (string, error) {
	return p.Mounter.Unmount(device)
}

// The actions on a mount do not check it is there: CheckMount asks MPD, the
// Tuner knows it from its state.

// UpdateMount makes MPD read the files of the USB storage mounted as name,
// without waiting for it.
func (p *Player) UpdateMount(name string) error {
	if err := p.Client.UpdateDB(name); err != nil {
		return fmt.Errorf("error updating %s: %w", name, err)
	}
	return nil
}

// PlayMount replaces the queue with the files of the USB storage mounted as
// name and starts playback.
func (p *Player) PlayMount(ctx context.Context, name string) error {
	if err := p.Client.StartUSBPlayback(ctx, name); err != nil {
		return fmt.Errorf("error playing %s: %w", name, err)
	}
	return nil
}

// StopMount stops playback when a file of the USB storage mounted as name is
// playing. The queue is left untouched.
func (p *Player) StopMount(name string) error {
	if err := p.Client.StopIfPlaying(mpdplayer.MountPrefix(name)); err != nil {
		return fmt.Errorf("error stopping %s playback: %w", name, err)
	}
	return nil
}

// ClearMount stops playback when a file of the USB storage mounted as name
// is playing, then removes its files from the queue.
func (p *Player) ClearMount(name string) error {
	if err := p.Client.StopAndRemove(mpdplayer.MountPrefix(name)); err != nil {
		return fmt.Errorf("error clearing %s files: %w", name, err)
	}
	return nil
}

// EjectMount clears the USB storage mounted as name, then unmounts it from MPD.
func (p *Player) EjectMount(name string) error {
	// Clear first so MPD is not left reading a storage that is going away
	if err := p.ClearMount(name); err != nil {
		log.Printf("warning: %v", err)
	}
	if err := p.Client.Unmount(name); err != nil {
		return fmt.Errorf("error unmounting %s: %w", name, err)
	}
	return nil
}

// CheckMount fails with mpdplayer.ErrUnknownMount unless name is a USB
// storage mounted in MPD, asking MPD.
func (p *Player) CheckMount(name string) error {
	mounts, err := p.Mounts()
	if err != nil {
		return err
	}
	return FindMount(mounts, name)
}

// FindMount fails with mpdplayer.ErrUnknownMount unless name is in mounts.
func FindMount(mounts []mpdplayer.Mount, name string) error {
	if !slices.ContainsFunc(mounts, func(m mpdplayer.Mount) bool { return m.Name == name }) {
		return fmt.Errorf("%s: %w", name, mpdplayer.ErrUnknownMount)
	}
	return nil
}

// EjectDisc clears the disc tracks and ejects the disc in drive. An empty
// drive stands for the drive holding a disc, or the only drive when empty.
func (p *Player) EjectDisc(drive string) error {
	drive, err := EjectDrive(drive)
	if err != nil {
		return err
	}
	// Clear first so MPD is not left reading a disc that is going away
	if err := p.ClearDisc(); err != nil {
		log.Printf("warning: %v", err)
	}
	if err := cdrom.Eject(drive); err != nil {
		return fmt.Errorf("error ejecting %s: %w", drive, err)
	}
	return nil
}

// EjectDrive is drive, or the drive to eject when empty.
func EjectDrive(drive string) (string, error) {
	if drive != "" {
		return drive, nil
	}
	return detect.FindEjectDrive()
}

func (p *Player) NotifyEvent(name string) {
	if p.Notifier != nil {
		p.Notifier.PlayEvent(name)
	}
}
