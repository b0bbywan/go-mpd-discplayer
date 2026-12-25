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

	"github.com/b0bbywan/go-disc-cuer/config"
	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/mounts"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
	"github.com/b0bbywan/go-mpd-discplayer/webradios/radiobrowser"
)

const (
	AppName          = "mpd-discplayer"
	defaultMpdFolder = "/var/lib/mpd/music"
)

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
	Cuer      cueResolver // nil when the cuer config is invalid, discs then play without metadata
	Notifier  *notifications.Notifier
	Mounter   deviceMounter
	scheduler *scheduler
	Webradios webradios.File // "" while the playlist folder of MPD is unknown
	// Directories are the webradio directories to search, by name
	Directories map[string]webradios.Directory
}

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
	viper.SetDefault("Webradios.RadioBrowser.Enabled", true)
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
	if err = setMpdFolders(mpdClient); err != nil {
		log.Printf("warning: %v", err)
	}

	cuerCacheLocation := filepath.Join(
		viper.GetString("MPDLibraryFolder"),
		viper.GetString("MPDCueSubfolder"),
	)
	var cuer cueResolver
	if cuerConfig, err := config.NewConfig(AppName, AppVersion, cuerCacheLocation); err != nil {
		log.Printf("Failed to create Cuer Config: %v", err)
	} else {
		cuer = cueCache{Generator: cue.New(cuerConfig), location: cuerConfig.GetCacheLocation()}
	}

	mountConfig := mounts.NewMountConfig(
		viper.GetString("MPDLibraryFolder"),
		viper.GetString("MPDUSBSubfolder"),
		viper.GetString("MountConfig"),
	)
	mounter, err := mounts.NewMountManager(mountConfig, mpdClient)
	if err != nil {
		return nil, fmt.Errorf("USB Playback disabled: Failed to create mount manager: %w", err)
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
		cancel:    cancel,
		discSpeed: viper.GetInt("DiscSpeed"),
		Client:    mpdClient,
		Cuer:      cuer,
		Notifier:  notifier,
		Mounter:   mounter,
		scheduler: scheduler,
		Webradios: webradioFile(viper.GetString("MPDPlaylistFolder")),

		Directories: webradioDirectories(),
	}, nil
}

// webradioDirectories are the webradio directories enabled in the
// configuration.
func webradioDirectories() map[string]webradios.Directory {
	directories := map[string]webradios.Directory{}
	if viper.GetBool("Webradios.RadioBrowser.Enabled") {
		directories[radiobrowser.Name] = radiobrowser.New(AppName + "/" + AppVersion)
	}
	return directories
}

// webradioFile is the webradio playlist of the MPD playlist folder dir, ""
// when dir is unknown.
func webradioFile(dir string) webradios.File {
	if dir == "" {
		return ""
	}
	return webradios.NewFile(dir)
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
	drive, err := audioDiscDrive(drive)
	if err != nil {
		return err
	}
	p.setDiscSpeed(drive)
	res, err := p.resolveDisc(ctx, drive)
	if err != nil {
		return err
	}
	return p.startDisc(ctx, drive, res)
}

// audioDiscDrive is drive, or the drive holding an audio disc when empty.
func audioDiscDrive(drive string) (string, error) {
	if drive != "" {
		return drive, nil
	}
	return detect.FindAudioDisc()
}

func (p *Player) setDiscSpeed(drive string) {
	if err := hwcontrol.SetDiscSpeed(drive, p.discSpeed); err != nil {
		log.Printf("warning: failed to set disc speed on %s: %v", drive, err)
	}
}

// resolveDisc resolves the CUE sheet of the disc in drive, reading its TOC.
// It returns nil when the disc cannot be resolved, the disc then playing
// without metadata. It fails only when ctx has ended: the disc may be a known
// one.
func (p *Player) resolveDisc(ctx context.Context, drive string) (*cue.Result, error) {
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

// startDisc replaces the queue with the disc in drive and starts playback,
// from the CUE sheet of res when there is one. Nothing is done once ctx has
// ended.
func (p *Player) startDisc(ctx context.Context, drive string, res *cue.Result) error {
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

// playback reads the playback state, the songs of mounts coming from a USB
// storage.
func (p *Player) playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error) {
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

// PlayMount replaces the queue with the files of the USB storage mounted as
// name and starts playback.
func (p *Player) PlayMount(ctx context.Context, name string) error {
	if err := p.checkMount(name); err != nil {
		return err
	}
	return p.playMount(ctx, name)
}

func (p *Player) playMount(ctx context.Context, name string) error {
	if err := p.Client.StartUSBPlayback(ctx, name); err != nil {
		return fmt.Errorf("error playing %s: %w", name, err)
	}
	return nil
}

// StopMount stops playback when a file of the USB storage mounted as name is
// playing. The queue is left untouched.
func (p *Player) StopMount(name string) error {
	if err := p.checkMount(name); err != nil {
		return err
	}
	return p.stopMount(name)
}

func (p *Player) stopMount(name string) error {
	if err := p.Client.StopIfPlaying(mpdplayer.MountPrefix(name)); err != nil {
		return fmt.Errorf("error stopping %s playback: %w", name, err)
	}
	return nil
}

// ClearMount stops playback when a file of the USB storage mounted as name
// is playing, then removes its files from the queue.
func (p *Player) ClearMount(name string) error {
	if err := p.checkMount(name); err != nil {
		return err
	}
	return p.clearMount(name)
}

func (p *Player) clearMount(name string) error {
	if err := p.Client.StopAndRemove(mpdplayer.MountPrefix(name)); err != nil {
		return fmt.Errorf("error clearing %s files: %w", name, err)
	}
	return nil
}

// EjectMount clears the USB storage mounted as name, then unmounts it from MPD.
func (p *Player) EjectMount(name string) error {
	if err := p.checkMount(name); err != nil {
		return err
	}
	return p.ejectMount(name)
}

func (p *Player) ejectMount(name string) error {
	// Clear first so MPD is not left reading a storage that is going away
	if err := p.clearMount(name); err != nil {
		log.Printf("warning: %v", err)
	}
	if err := p.Client.Unmount(name); err != nil {
		return fmt.Errorf("error unmounting %s: %w", name, err)
	}
	return nil
}

// checkMount fails with mpdplayer.ErrUnknownMount unless name is a USB
// storage mounted in MPD, asking MPD.
func (p *Player) checkMount(name string) error {
	mounts, err := p.Mounts()
	if err != nil {
		return err
	}
	return findMount(mounts, name)
}

// errMountsUnknown is a mount missing from the state while MPD cannot be
// reached: it may be mounted all the same.
var errMountsUnknown = fmt.Errorf("%w: mounts unknown, no connection to MPD", mpdplayer.ErrMPD)

// findMount fails with mpdplayer.ErrUnknownMount unless name is in mounts.
func findMount(mounts []mpdplayer.Mount, name string) error {
	if !slices.ContainsFunc(mounts, func(m mpdplayer.Mount) bool { return m.Name == name }) {
		return fmt.Errorf("%s: %w", name, mpdplayer.ErrUnknownMount)
	}
	return nil
}

// EjectDisc clears the disc tracks and ejects the disc in drive. An empty
// drive stands for the drive holding a disc, or the only drive when empty.
func (p *Player) EjectDisc(drive string) error {
	drive, err := ejectDrive(drive)
	if err != nil {
		return err
	}
	// Clear first so MPD is not left reading a disc that is going away
	if err := p.ClearDisc(); err != nil {
		log.Printf("warning: %v", err)
	}
	if err := hwcontrol.EjectDisc(drive); err != nil {
		return fmt.Errorf("error ejecting %s: %w", drive, err)
	}
	return nil
}

// ejectDrive is drive, or the drive to eject when empty.
func ejectDrive(drive string) (string, error) {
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

// setMpdFolders sets the folders of MPD left to their defaults to the ones MPD
// tells.
func setMpdFolders(mpdClient *mpdplayer.ReconnectingMPDClient) error {
	library := viper.GetString("MPDLibraryFolder") == defaultMpdFolder
	playlists := viper.GetString("MPDPlaylistFolder") == ""
	if !library && !playlists {
		return nil
	}
	folders, err := mpdClient.GetFolders()
	if err != nil {
		return fmt.Errorf("warning: Couldn't get the folders of mpd: %w", err)
	}
	if playlists && folders.Playlists != "" {
		viper.Set("MPDPlaylistFolder", folders.Playlists)
		log.Printf("Overriding MPDPlaylistFolder with playlist directory from MPD: %s", folders.Playlists)
	}
	if library {
		if folders.Music == "" {
			return fmt.Errorf("warning: music_directory not found in mpd config")
		}
		viper.Set("MPDLibraryFolder", folders.Music)
		log.Printf("Overriding MPDLibraryFolder with music directory from MPD: %s", folders.Music)
	}
	return nil
}
