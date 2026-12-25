// Package player drives MPD and the drives.
package player

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-disc-cuer/cdrom"
	"github.com/b0bbywan/go-disc-cuer/cue"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// Player drives MPD and the drives. It knows nothing of what is plugged in or
// playing, only the folders found by SetupFolders: the state is the Tuner's.
type Player struct {
	client      Client
	notifier    *notifications.Notifier
	discSpeed   int
	directories map[string]webradios.Directory
	trackCount  func(drive string) (int, error)

	// Set once by SetupFolders. The daemon calls it while the web API runs:
	// the Tuner reads them only once it is ready.
	cuer      Cuer           // nil when the cuer config is invalid, discs then play without metadata
	mounter   Mounter        // nil until then
	webradios webradios.File // "" while the playlist folder of MPD is unknown

	folders    mpdplayer.Folders // the configured ones, "" for one MPD has to tell
	newCuer    func(library string) Cuer
	newMounter func(library string) (Mounter, error)
}

// Close waits for the MPD command under way: end the ctx of the player first,
// not to wait for a reconnection.
func (p *Player) Close() {
	if p.client != nil {
		p.client.Disconnect()
	}
	if p.notifier != nil {
		p.notifier.Close()
	}
}

// The steps of playing a disc are the Tuner's to put together: the state changes
// between them.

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

// TrackCount reads the number of tracks of the disc in drive from its TOC.
func (p *Player) TrackCount(drive string) (int, error) {
	return p.trackCount(drive)
}

// ResolveDisc resolves the CUE sheet of the disc in drive, reading its TOC.
// It returns nil when the disc cannot be resolved, the disc then playing
// without metadata. It fails only when ctx has ended: the disc may be a known
// one.
func (p *Player) ResolveDisc(ctx context.Context, drive string) (*cue.Result, error) {
	if p.cuer == nil {
		return nil, nil
	}
	res, err := p.cuer.Resolve(ctx, cue.Options{Device: drive})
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
	if err := p.client.StartDiscPlayback(ctx, drive, cuePath); err != nil {
		return fmt.Errorf("error adding tracks: %w", err)
	}
	return nil
}

// PlayStream replaces the queue with url, a webradio for instance, and starts playback.
func (p *Player) PlayStream(url string) error {
	if err := p.client.StartPlayback(url); err != nil {
		return fmt.Errorf("error playing %s: %w", url, err)
	}
	return nil
}

// PlayWebradio replaces the queue with the webradio at pos in the webradio
// playlist, and starts playback.
func (p *Player) PlayWebradio(pos int) error {
	if err := p.client.StartPlaylistEntry(webradios.Playlist, pos); err != nil {
		return fmt.Errorf("error playing the webradio %d: %w", pos+1, err)
	}
	return nil
}

// ReadWebradios reads the webradio playlist. It fails with
// webradios.ErrNoFolder while the playlist folder of MPD is unknown.
func (p *Player) ReadWebradios() ([]webradios.Webradio, error) {
	if p.webradios == "" {
		return nil, webradios.ErrNoFolder
	}
	return p.webradios.Read()
}

// WriteWebradios replaces the webradio playlist with list, failing as
// ReadWebradios does.
func (p *Player) WriteWebradios(list []webradios.Webradio) error {
	if p.webradios == "" {
		return webradios.ErrNoFolder
	}
	return p.webradios.Write(list)
}

// WebradioDirectories are the names of the directories to search, sorted.
func (p *Player) WebradioDirectories() []string {
	return slices.Sorted(maps.Keys(p.directories))
}

// SearchWebradios searches the webradios of directory. It fails with
// webradios.ErrUnknownDirectory for one that is not enabled.
func (p *Player) SearchWebradios(ctx context.Context, directory string, q webradios.Query) (found []webradios.Webradio, more bool, err error) {
	d, err := p.webradioDirectory(directory)
	if err != nil {
		return nil, false, err
	}
	return d.Search(ctx, q)
}

// WebradioFilterValues lists the values of a filter of directory, failing as
// SearchWebradios does.
func (p *Player) WebradioFilterValues(ctx context.Context, directory string, f webradios.Filter, q webradios.FilterQuery) (values []webradios.FilterValue, more bool, err error) {
	d, err := p.webradioDirectory(directory)
	if err != nil {
		return nil, false, err
	}
	return d.FilterValues(ctx, f, q)
}

// ReportPlay tells the directories asking for it that w is played, and waits for
// their answers. A failure is only logged.
func (p *Player) ReportPlay(ctx context.Context, w webradios.Webradio) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for name, directory := range p.directories {
		reporter, ok := directory.(webradios.PlayReporter)
		if !ok {
			continue
		}
		wg.Go(func() {
			if err := reporter.ReportPlay(ctx, w); err != nil {
				log.Printf("warning: failed to report the play of %s to %s: %v", w.URL, name, err)
			}
		})
	}
}

func (p *Player) webradioDirectory(name string) (webradios.Directory, error) {
	d, ok := p.directories[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, webradios.ErrUnknownDirectory)
	}
	return d, nil
}

// Play resumes playback, or starts the queue again after a stop.
func (p *Player) Play() error {
	if err := p.client.Play(); err != nil {
		return fmt.Errorf("error starting playback: %w", err)
	}
	return nil
}

// Pause pauses playback, whatever is playing.
func (p *Player) Pause() error {
	if err := p.client.Pause(); err != nil {
		return fmt.Errorf("error pausing playback: %w", err)
	}
	return nil
}

// Next plays the next song of the queue.
func (p *Player) Next() error {
	if err := p.client.Next(); err != nil {
		return fmt.Errorf("error playing the next song: %w", err)
	}
	return nil
}

// Previous plays the previous song of the queue.
func (p *Player) Previous() error {
	if err := p.client.Previous(); err != nil {
		return fmt.Errorf("error playing the previous song: %w", err)
	}
	return nil
}

// Stop stops playback, whatever is playing. The queue is left untouched.
func (p *Player) Stop() error {
	if err := p.client.Stop(); err != nil {
		return fmt.Errorf("error stopping playback: %w", err)
	}
	return nil
}

// StopDisc stops playback when a disc track is playing. The queue is left untouched.
func (p *Player) StopDisc() error {
	if err := p.client.StopIfPlaying(p.client.DiscPrefixes()...); err != nil {
		return fmt.Errorf("error stopping disc playback: %w", err)
	}
	return nil
}

// ClearDisc stops playback when a disc track is playing, then removes the
// disc tracks from the queue.
func (p *Player) ClearDisc() error {
	if err := p.client.StopAndRemove(p.client.DiscPrefixes()...); err != nil {
		return fmt.Errorf("error clearing disc tracks: %w", err)
	}
	return nil
}

// Mounts lists the USB storages mounted in MPD. The list is empty with the
// symlink mount method, where MPD mounts nothing.
func (p *Player) Mounts() ([]mpdplayer.Mount, error) {
	mounts, err := p.client.USBMounts()
	if err != nil {
		return nil, fmt.Errorf("error listing mounts: %w", err)
	}
	return mounts, nil
}

// Status reads the playback state and the USB storages mounted in MPD.
func (p *Player) Status() (mpdplayer.Status, error) {
	status, err := p.client.Status()
	if err != nil {
		return mpdplayer.Status{}, fmt.Errorf("error reading status: %w", err)
	}
	return status, nil
}

// Watch tells w of the changes of MPD until ctx is done.
func (p *Player) Watch(ctx context.Context, w mpdplayer.Watch) {
	p.client.Watch(ctx, w)
}

// Playback reads the playback state, the songs of mounts coming from a USB
// storage.
func (p *Player) Playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error) {
	pb, err := p.client.Playback(mounts)
	if err != nil {
		return mpdplayer.Playback{}, fmt.Errorf("error reading status: %w", err)
	}
	return pb, nil
}

// SongCover reads the cover of the song at uri in MPD.
func (p *Player) SongCover(uri string) ([]byte, error) {
	cover, err := p.client.SongCover(uri)
	if err != nil {
		return nil, fmt.Errorf("error reading cover: %w", err)
	}
	return cover, nil
}

var errNoMounter = errors.New("cannot mount before SetupFolders")

// MountUSB exposes device to MPD and returns the name of the mount, its path in
// the library. It fails before SetupFolders, as UnmountUSB does.
func (p *Player) MountUSB(ctx context.Context, device *udev.Device) (string, error) {
	if p.mounter == nil {
		return "", errNoMounter
	}
	return p.mounter.Mount(ctx, device)
}

// UnmountUSB takes device, which was unplugged, away from MPD and returns the
// name its mount had.
func (p *Player) UnmountUSB(device *udev.Device) (string, error) {
	if p.mounter == nil {
		return "", errNoMounter
	}
	return p.mounter.Unmount(device)
}

// The actions on a mount do not check it is there: CheckMount asks MPD, the
// Tuner knows it from its state.

// UpdateMount makes MPD read the files of the USB storage mounted as name,
// without waiting for it.
func (p *Player) UpdateMount(name string) error {
	if err := p.client.UpdateDB(name); err != nil {
		return fmt.Errorf("error updating %s: %w", name, err)
	}
	return nil
}

// PlayMount replaces the queue with the files of the USB storage mounted as
// name and starts playback.
func (p *Player) PlayMount(ctx context.Context, name string) error {
	if err := p.client.StartUSBPlayback(ctx, name); err != nil {
		return fmt.Errorf("error playing %s: %w", name, err)
	}
	return nil
}

// StopMount stops playback when a file of the USB storage mounted as name is
// playing. The queue is left untouched.
func (p *Player) StopMount(name string) error {
	if err := p.client.StopIfPlaying(mpdplayer.MountPrefix(name)); err != nil {
		return fmt.Errorf("error stopping %s playback: %w", name, err)
	}
	return nil
}

// ClearMount stops playback when a file of the USB storage mounted as name
// is playing, then removes its files from the queue.
func (p *Player) ClearMount(name string) error {
	if err := p.client.StopAndRemove(mpdplayer.MountPrefix(name)); err != nil {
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
	if err := p.client.Unmount(name); err != nil {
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
	if p.notifier != nil {
		p.notifier.PlayEvent(name)
	}
}
