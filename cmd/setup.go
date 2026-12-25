package cmd

import (
	"fmt"
	"log"
	"path/filepath"

	"github.com/spf13/viper"

	"github.com/b0bbywan/go-disc-cuer/config"
	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/mounts"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

const defaultMpdFolder = "/var/lib/mpd/music"

// setupFolders sets Cuer, Mounter and Webradios in the folders of MPD, in the
// configured or default ones while MPD cannot be reached.
func (p *Player) setupFolders() error {
	folders, err := p.Client.GetFolders(p.folders)
	if err != nil {
		log.Printf("warning: %v", err)
		folders = p.folders
	}
	if folders.Music == "" {
		folders.Music = defaultMpdFolder
		log.Printf("warning: music directory of MPD unknown, using %s", folders.Music)
	}
	mounter, err := p.newMounter(folders.Music)
	if err != nil {
		return err
	}
	p.Mounter = mounter
	p.Cuer = p.newCuer(folders.Music)
	p.Webradios = webradioFile(folders.Playlists)
	return nil
}

// configuredFolders are the folders of the config, "" for one left to its
// default, that MPD has to tell.
func configuredFolders() mpdplayer.Folders {
	folders := mpdplayer.Folders{
		Music:     viper.GetString("MPDLibraryFolder"),
		Playlists: viper.GetString("MPDPlaylistFolder"),
	}
	if folders.Music == defaultMpdFolder {
		folders.Music = ""
	}
	return folders
}

// cuerBuilder returns the function building the cuer of a music folder, nil
// when the cuer config is invalid. The config is read here only: NewConfig
// writes in viper, which is not safe once the daemon runs.
func cuerBuilder() func(library string) cueResolver {
	cueFolder := viper.GetString("MPDCueSubfolder")
	defaultCache := filepath.Join(defaultMpdFolder, cueFolder)
	cuerConfig, err := config.NewConfig(AppName, AppVersion, defaultCache)
	if err != nil {
		log.Printf("Failed to create Cuer Config: %v", err)
		return func(string) cueResolver { return nil }
	}
	return func(library string) cueResolver {
		cfg := *cuerConfig
		// Any other location comes from cacheLocation in the config
		if cfg.CacheLocation == defaultCache {
			cfg.CacheLocation = filepath.Join(library, cueFolder)
		}
		return cueCache{Generator: cue.New(&cfg), location: cfg.CacheLocation}
	}
}

// mounterBuilder returns the function building the mounter of a music folder.
// It fails at once when the config is invalid.
func mounterBuilder(client *mpdplayer.ReconnectingMPDClient) (func(library string) (deviceMounter, error), error) {
	usbFolder := viper.GetString("MPDUSBSubfolder")
	method := viper.GetString("MountConfig")
	if err := mounts.CheckMethod(method); err != nil {
		return nil, fmt.Errorf("invalid MountConfig: %w", err)
	}
	return func(library string) (deviceMounter, error) {
		mounter, err := mounts.NewMountManager(mounts.NewMountConfig(library, usbFolder, method), client)
		if err != nil {
			return nil, fmt.Errorf("failed to create mount manager: %w", err)
		}
		return mounter, nil
	}, nil
}

// webradioFile is the webradio playlist of the MPD playlist folder dir, ""
// when dir is unknown.
func webradioFile(dir string) state.WebradioFile {
	if dir == "" {
		return ""
	}
	return state.NewWebradioFile(dir)
}
