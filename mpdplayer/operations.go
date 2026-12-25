package mpdplayer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/fhs/gompd/v2/mpd"

	"github.com/b0bbywan/go-mpd-discplayer/internal/retry"
)

const (
	CDDAPathPrefix = "cdda://"
	udisksScheme   = "udisks://"

	dbUpdateTimeout  = 30 * time.Second
	dbUpdateInterval = 500 * time.Millisecond
)

type PlaybackAction func(client *mpd.Client, device string) error

// StartDiscPlayback replaces the queue with the disc in device and starts
// playback. The tracks come from the CUE sheet at cuePath in the cache, or
// straight from the drive, without metadata, when cuePath is empty or cannot be
// loaded. Nothing is done once ctx has ended.
func (rc *ReconnectingMPDClient) StartDiscPlayback(ctx context.Context, device, cuePath string) error {
	return rc.startPlayback(ctx, func(client *mpd.Client, device string) error {
		return loadDisc(client, device, rc.CueURIs(cuePath))
	}, device)
}

// StartUSBPlayback replaces the queue with the files under label and starts
// playback, once MPD has them in its database. Until then the queue and the
// playback are left as they are, and so they stay when the update fails, the
// connection to MPD is lost or ctx ends.
func (rc *ReconnectingMPDClient) StartUSBPlayback(ctx context.Context, label string) error {
	var updater *mpd.Client
	if err := rc.execute(func(client *mpd.Client) error {
		updater = client
		return updateDB(client, label)
	}); err != nil {
		return err
	}
	if err := rc.waitDBUpdate(ctx, updater); err != nil {
		return fmt.Errorf("failed to wait for the database update of %s: %w", label, err)
	}
	log.Printf("Adding %s files to queue...", label)
	return rc.startPlayback(ctx, addUri, label)
}

func (rc *ReconnectingMPDClient) StartPlayback(uri string) error {
	return rc.startPlayback(context.Background(), addUri, uri)
}

// StartPlaylistEntry replaces the queue with the entry at pos, from 0, of the
// playlist name, and starts playback. Unlike its URL alone, it has the tags the
// playlist gives it.
func (rc *ReconnectingMPDClient) StartPlaylistEntry(name string, pos int) error {
	return rc.startPlayback(context.Background(), func(client *mpd.Client, name string) error {
		return client.PlaylistLoad(name, pos, pos+1)
	}, name)
}

// StartDiscPlayback now accepts a custom playback function
func (rc *ReconnectingMPDClient) startPlayback(ctx context.Context, playbackFunc PlaybackAction, device string) error {
	return rc.execute(func(client *mpd.Client) error {
		// Checked with the client locked: what starts before ctx ends is
		// stopped or cleared by the action ending it, and nothing starts
		// afterwards
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := clearQueue(client); err != nil {
			return fmt.Errorf("failed to clear MPD queue: %w", err)
		}
		// Use the provided playback function
		if err := playbackFunc(client, device); err != nil {
			return fmt.Errorf("failed to load playlist: %w", err)
		}
		return client.Play(-1)
	})
}

// Stop stops playback, whatever is playing. The queue is left untouched.
func (rc *ReconnectingMPDClient) Stop() error {
	return rc.execute(func(client *mpd.Client) error {
		if err := client.Stop(); err != nil {
			return fmt.Errorf("error: Failed to stop MPD playback: %w", err)
		}
		return nil
	})
}

// Play resumes playback when it is paused, or starts the current song again
// after a stop, the first one of the queue when there is none.
func (rc *ReconnectingMPDClient) Play() error {
	return rc.execute(func(client *mpd.Client) error {
		if err := client.Play(-1); err != nil {
			return fmt.Errorf("failed to start MPD playback: %w", err)
		}
		return nil
	})
}

// Pause pauses playback.
func (rc *ReconnectingMPDClient) Pause() error {
	return rc.execute(func(client *mpd.Client) error {
		if err := client.Pause(true); err != nil {
			return fmt.Errorf("failed to pause MPD playback: %w", err)
		}
		return nil
	})
}

// Next plays the next song of the queue. MPD stops after the last one.
func (rc *ReconnectingMPDClient) Next() error {
	return rc.execute(func(client *mpd.Client) error {
		if err := client.Next(); err != nil {
			return fmt.Errorf("failed to play the next song: %w", err)
		}
		return nil
	})
}

// Previous plays the previous song of the queue.
func (rc *ReconnectingMPDClient) Previous() error {
	return rc.execute(func(client *mpd.Client) error {
		if err := client.Previous(); err != nil {
			return fmt.Errorf("failed to play the previous song: %w", err)
		}
		return nil
	})
}

// DiscPrefixes are the path prefixes of the disc tracks: CDDA tracks, and
// the tracks of the disc CUE sheets when MPD lists them in its library.
func (rc *ReconnectingMPDClient) DiscPrefixes() []string {
	return discPrefixes(rc.mpcConfig.CueFolder)
}

func discPrefixes(cueFolder string) []string {
	folder, ok := libraryFolder(cueFolder)
	// The library root would give an empty prefix, matching every file
	if !ok || folder == "." {
		return []string{CDDAPathPrefix}
	}
	return []string{CDDAPathPrefix, folder + "/"}
}

// CueURIs are the paths MPD may load the cached CUE sheet at cuePath from, in
// the order to try them, none when cuePath is empty. The path in the library
// comes first: MPD refuses an absolute path over TCP. The absolute one, for a
// cache out of the library, also covers an MPDLibraryFolder that is not the
// one of MPD.
func (rc *ReconnectingMPDClient) CueURIs(cuePath string) []string {
	return cueURIs(rc.mpcConfig.CueFolder, cuePath)
}

func cueURIs(cueFolder, cuePath string) []string {
	if cuePath == "" {
		return nil
	}
	folder, ok := libraryFolder(cueFolder)
	if !ok {
		return []string{cuePath}
	}
	// The cache holds each sheet in a directory named after the disc id
	dir, file := path.Split(cuePath)
	return []string{path.Join(folder, path.Base(dir), file), cuePath}
}

// libraryFolder returns the path of cueFolder in the MPD library, "." for its
// root, and false when it is out of it. cueFolder is taken as the CUE cache
// path is built, joined to the library with filepath.Join, which cleans it and
// keeps an absolute path inside the library.
func libraryFolder(cueFolder string) (string, bool) {
	folder := path.Clean(strings.TrimPrefix(path.Clean(cueFolder), "/"))
	return folder, folder != ".." && !strings.HasPrefix(folder, "../")
}

// StopIfPlaying stops playback when the current song path starts with one
// of prefixes. The queue is left untouched.
func (rc *ReconnectingMPDClient) StopIfPlaying(prefixes ...string) error {
	return rc.execute(func(client *mpd.Client) error {
		return stopIfPlaying(client, prefixes)
	})
}

// StopAndRemove stops playback when the current song path starts with one of
// prefixes, then removes the songs under them from the queue.
func (rc *ReconnectingMPDClient) StopAndRemove(prefixes ...string) error {
	return rc.execute(func(client *mpd.Client) error {
		if err := stopIfPlaying(client, prefixes); err != nil {
			return err
		}
		return deleteFromPlaylist(client, prefixes)
	})
}

func (rc *ReconnectingMPDClient) Mount(identifiers []string, label string) error {
	return rc.execute(func(client *mpd.Client) error {
		// MPD may have restored the mount from its state file
		if isMounted(client, identifiers, label) {
			return nil
		}
		neighborURI, err := findNeighbor(client, identifiers)
		if err != nil {
			return fmt.Errorf("failed to find neighbor for %v: %w", identifiers, err)
		}
		if err := mount(client, neighborURI, label); err != nil {
			return fmt.Errorf("failed to mount %s -> %s: %w", neighborURI, label, err)
		}
		return nil
	})
}

// UpdateDB triggers a database update of uri without waiting for it.
func (rc *ReconnectingMPDClient) UpdateDB(uri string) error {
	return rc.execute(func(client *mpd.Client) error {
		return updateDB(client, uri)
	})
}

func updateDB(client *mpd.Client, uri string) error {
	if _, err := client.Update(uri); err != nil {
		return fmt.Errorf("failed to update database: %w", err)
	}
	return nil
}

// waitDBUpdate waits for MPD to have no database update running, until ctx
// ends. The client is locked only to read the status, so that the other
// actions go through meanwhile. It fails once updater, the connection that
// asked for the update, is replaced: MPD may have restarted, and then reports
// no update although it did not finish this one.
func (rc *ReconnectingMPDClient) waitDBUpdate(ctx context.Context, updater *mpd.Client) error {
	var lost bool
	err := retry.Until(ctx, dbUpdateTimeout, dbUpdateInterval, func() error {
		var updating bool
		if err := rc.execute(func(client *mpd.Client) error {
			if lost = client != updater; lost {
				return nil
			}
			status, err := client.Status()
			_, updating = status["updating_db"]
			return err
		}); err != nil {
			return err
		}
		if updating {
			return fmt.Errorf("update not finished after %s", dbUpdateTimeout)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if lost {
		return fmt.Errorf("%w: connection lost during the update", ErrMPD)
	}
	log.Println("Database update finished.")
	return nil
}

// Mount is a USB storage mounted in MPD.
type Mount struct {
	Name    string // mount path in the MPD library
	Storage string // udisks URI
}

// USBMounts lists the USB storages mounted in MPD. Other storages (nfs,
// smb...) are left out.
func (rc *ReconnectingMPDClient) USBMounts() ([]Mount, error) {
	var usb []Mount
	err := rc.execute(func(client *mpd.Client) error {
		var err error
		usb, err = usbMounts(client)
		return err
	})
	return usb, err
}

// MountPrefix is the path prefix of the files of the mount named name, the
// trailing slash keeping MYUSB from matching MYUSB2.
func MountPrefix(name string) string {
	return name + "/"
}

// Unmount unmounts label from MPD. A label already unmounted, by an eject
// from the API for instance, is not an error.
func (rc *ReconnectingMPDClient) Unmount(label string) error {
	return rc.execute(func(client *mpd.Client) error {
		mounts, err := listMounts(client)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(mounts, func(m mpd.Attrs) bool { return m["mount"] == label }) {
			return nil
		}
		if err := unmount(client, label); err != nil {
			return fmt.Errorf("failed to unmount %s: %w", label, err)
		}
		return nil
	})
}

// ClearStaleMounts unmounts udisks mounts whose storage matches none of the
// identifiers of the devices currently plugged in. Other storages (nfs, smb...)
// are left untouched.
func (rc *ReconnectingMPDClient) ClearStaleMounts(present []string) error {
	return rc.execute(func(client *mpd.Client) error {
		mounts, err := listMounts(client)
		if err != nil {
			return fmt.Errorf("failed to list mounts: %w", err)
		}

		var errs []error
		for _, m := range mounts {
			storage, label := m["storage"], m["mount"]
			if label == "" || !strings.HasPrefix(storage, udisksScheme) || containsAny(storage, present) {
				continue
			}
			log.Printf("Unmounting stale mount %s (%s)", label, storage)
			if err := unmount(client, label); err != nil {
				errs = append(errs, err)
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("errors encountered while clearing mounts: %v", errs)
		}
		return nil
	})
}

// Folders are the folders MPD reads, "" for an unknown one.
type Folders struct {
	Music     string
	Playlists string
}

// GetFolders completes the configured folders with the ones MPD tells. It
// fails while MPD cannot be reached, not when MPD refuses to tell them: it
// does to a client on its Unix socket only.
func (rc *ReconnectingMPDClient) GetFolders(configured Folders) (Folders, error) {
	folders := configured
	if folders.Music != "" && folders.Playlists != "" {
		return folders, nil
	}
	var config mpd.Attrs
	err := rc.execute(func(client *mpd.Client) error {
		var err error
		config, err = client.Command("config").Attrs()
		return err
	})
	if isRefused(err) {
		log.Printf("warning: MPD does not tell its folders: %v", err)
		return folders, nil
	}
	if err != nil {
		return Folders{}, fmt.Errorf("failed to get MPD config from server: %w", err)
	}
	if dir := config["playlist_directory"]; folders.Playlists == "" && dir != "" {
		folders.Playlists = dir
		log.Printf("Overriding MPDPlaylistFolder with playlist directory from MPD: %s", dir)
	}
	if dir := config["music_directory"]; folders.Music == "" && dir != "" {
		folders.Music = dir
		log.Printf("Overriding MPDLibraryFolder with music directory from MPD: %s", dir)
	}
	return folders, nil
}

// loadDisc loads the CUE sheet from the first of cueURIs that works, falling
// back to the CDDA tracks of device when there is none.
func loadDisc(client *mpd.Client, device string, cueURIs []string) error {
	for _, uri := range cueURIs {
		err := loadCue(client, uri)
		if err == nil {
			return nil
		}
		log.Printf("info: %v", err)
	}
	log.Printf("info: No valid CUE file, trying to load CDDA tracks")
	if err := loadCDDATracks(client, device); err != nil {
		return fmt.Errorf("failed to load CD, no valid CUE file and unable to load CDDA tracks: %w", err)
	}
	return nil
}

// clearQueue clears the MPD playlist.
func clearQueue(client *mpd.Client) error {
	if err := client.Clear(); err != nil {
		return fmt.Errorf("failed to clear MPD playlist: %w", err)
	}
	log.Println("info: MPD queue cleared")
	return nil
}

// loadCDDATracks adds individual CDDA tracks to the MPD playlist based on the track count.
func loadCDDATracks(client *mpd.Client, device string) error {
	trackCount, err := getTrackCount(device)
	if err != nil {
		return fmt.Errorf("failed to get track count: %w", err)
	}

	return addTracks(client, trackCount)
}

func loadCue(client *mpd.Client, uri string) error {
	log.Printf("info: Loading playlist from %s\n", uri)
	if err := client.PlaylistLoad(uri, -1, -1); err != nil {
		return fmt.Errorf("failed to load CUE playlist %s: %w", uri, err)
	}
	return nil
}

// addTracks adds individual CDDA tracks to the MPD playlist based on the specified track count.
func addTracks(client *mpd.Client, trackCount int) error {
	for track := 1; track <= trackCount; track++ {
		if err := addUri(client, fmt.Sprintf("%s/%d", CDDAPathPrefix, track)); err != nil {
			return fmt.Errorf("failed to add track %d: %w", track, err)
		}
	}
	log.Printf("info: Added %d tracks to the playlist", trackCount)
	return nil
}

func stopIfPlaying(client *mpd.Client, prefixes []string) error {
	if !checkPathPlaying(client, prefixes) {
		return nil
	}
	if err := client.Stop(); err != nil {
		return fmt.Errorf("error: Failed to stop MPD playback: %w", err)
	}
	return nil
}

func checkPathPlaying(client *mpd.Client, prefixes []string) bool {
	song, err := client.CurrentSong()
	if err != nil {
		return true
	}

	// Check if a song is currently playing
	if len(song) == 0 {
		return true
	}

	return checkSongPath(song, prefixes)
}

func checkSongPath(song mpd.Attrs, prefixes []string) bool {
	path, ok := song["file"]
	return ok && hasAnyPrefix(path, prefixes)
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func addUri(client *mpd.Client, uri string) error {
	if err := client.Add(uri); err != nil {
		return fmt.Errorf("failed to add uri %s: %w", uri, err)
	}
	return nil
}

func deleteFromPlaylist(client *mpd.Client, prefixes []string) error {
	playlist, err := client.PlaylistInfo(-1, -1)
	if err != nil {
		return fmt.Errorf("failed to fetch MPD playlist: %w", err)
	}

	start := -1 // Initialize start index to -1 to indicate no active range

	for i := len(playlist) - 1; i >= -1; i-- {
		if i >= 0 && checkSongPath(playlist[i], prefixes) {
			// Start a new range if not already started
			if start == -1 {
				start = i
			}
		} else if start != -1 {
			// End the current range and delete it
			if err := client.Delete(i+1, start+1); err != nil {
				return fmt.Errorf("failed to delete playlist range (%d, %d): %w", i+1, start, err)
			}
			log.Printf("info: Deleted songs from position %d to %d", i+1, start)
			start = -1 // Reset start index
		}
	}
	return nil
}

func findNeighbor(client *mpd.Client, identifiers []string) (string, error) {
	res, err := client.Command("listneighbors").AttrsList("neighbor")
	if err != nil {
		return "", fmt.Errorf("failed to list neighbors, is udisk neighbor plugin enabled?: %w", err)
	}
	for _, v := range res {
		if uri := v["neighbor"]; containsAny(uri, identifiers) {
			return uri, nil
		}
	}
	var neighbors []string
	for _, v := range res {
		neighbors = append(neighbors, v["neighbor"])
	}
	return "", fmt.Errorf("no neighbor found matching %v in %v", identifiers, neighbors)
}

func mount(client *mpd.Client, neighbor, label string) error {
	if err := client.Command("mount %s %s", label, neighbor).OK(); err != nil {
		return fmt.Errorf("Mount %s -> %s failed: %w", neighbor, label, err)
	}
	return nil
}

func unmount(client *mpd.Client, label string) error {
	if err := client.Command("unmount %s", label).OK(); err != nil {
		return fmt.Errorf("Unmount %s failed: %w", label, err)
	}
	return nil
}

func listMounts(client *mpd.Client) ([]mpd.Attrs, error) {
	res, err := client.Command("listmounts").AttrsList("mount")
	if err != nil {
		return nil, fmt.Errorf("failed to list MPD mounts: %w", err)
	}
	return res, nil
}

func usbMounts(client *mpd.Client) ([]Mount, error) {
	mounts, err := listMounts(client)
	if mpdErr := (mpd.Error{}); errors.As(err, &mpdErr) && mpdErr.Code == mpd.ErrorNoExist {
		// MPD without storage (no music_directory) answers "No database"
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var usb []Mount
	for _, m := range mounts {
		if m["mount"] != "" && strings.HasPrefix(m["storage"], udisksScheme) {
			usb = append(usb, Mount{Name: m["mount"], Storage: m["storage"]})
		}
	}
	return usb, nil
}

// isMounted reports whether label is already mounted on a storage matching
// one of the identifiers.
func isMounted(client *mpd.Client, identifiers []string, label string) bool {
	mounts, err := listMounts(client)
	if err != nil {
		return false
	}
	for _, m := range mounts {
		if m["mount"] == label && containsAny(m["storage"], identifiers) {
			return true
		}
	}
	return false
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if sub != "" && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
