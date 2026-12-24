// Package cmd schedules the daemon and runs the actions of the CLI.
package cmd

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/b0bbywan/go-disc-cuer/config"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/mounts"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
	"github.com/b0bbywan/go-mpd-discplayer/webradios/radiobrowser"
)

const AppName = "mpd-discplayer"

var AppVersion = "dev"

// readConfig loads the configuration. The other functions of this file read
// it: call it first.
func readConfig() error {
	viper.SetDefault("MPDConnection.Type", "tcp")
	viper.SetDefault("MPDConnection.Address", "127.0.0.1:6600")
	viper.SetDefault("MPDConnection.ReconnectWait", 30)
	viper.SetDefault("MPDLibraryFolder", player.DefaultMusicFolder)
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
	viper.SetDefault("API.Enabled", false)
	viper.SetDefault("API.Bind", "127.0.0.1")
	viper.SetDefault("API.Port", 8019)
	viper.SetDefault("API.Socket", "")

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

	if err := viper.ReadInConfig(); err != nil {
		// File not found is acceptable, only raise errors for other issues
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return fmt.Errorf("error reading config file: %w", err)
		}
	}
	return nil
}

// NewPlayer reads the config, without calling MPD: it may not be started yet.
// ctx ends the attempts to connect to MPD.
func NewPlayer(ctx context.Context) (*player.Player, error) {
	if err := readConfig(); err != nil {
		return nil, err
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
	return player.New(player.Config{
		Client:      mpdClient,
		Notifier:    notifications.NewNotifier(notificationConfig),
		DiscSpeed:   viper.GetInt("DiscSpeed"),
		Folders:     configuredFolders(),
		Directories: webradioDirectories(),
		NewCuer:     cuerBuilder(),
		NewMounter:  newMounter,
	}), nil
}

// configuredFolders are the folders of the config, "" for one left to its
// default, that MPD has to tell.
func configuredFolders() mpdplayer.Folders {
	folders := mpdplayer.Folders{
		Music:     viper.GetString("MPDLibraryFolder"),
		Playlists: viper.GetString("MPDPlaylistFolder"),
	}
	if folders.Music == player.DefaultMusicFolder {
		folders.Music = ""
	}
	return folders
}

// cuerBuilder returns the function building the cuer of a music folder, nil
// when the cuer config is invalid. The config is read here only: NewConfig
// writes in viper, which is not safe once the daemon runs.
func cuerBuilder() func(library string) player.Cuer {
	cueFolder := viper.GetString("MPDCueSubfolder")
	defaultCache := filepath.Join(player.DefaultMusicFolder, cueFolder)
	cuerConfig, err := config.NewConfig(AppName, AppVersion, defaultCache)
	if err != nil {
		log.Printf("Failed to create Cuer Config: %v", err)
		return func(string) player.Cuer { return nil }
	}
	return func(library string) player.Cuer {
		cfg := *cuerConfig
		// Any other location comes from cacheLocation in the config
		if cfg.CacheLocation == defaultCache {
			cfg.CacheLocation = filepath.Join(library, cueFolder)
		}
		return player.NewCuer(&cfg)
	}
}

// mounterBuilder returns the function building the mounter of a music folder.
// It fails at once when the config is invalid.
func mounterBuilder(client *mpdplayer.ReconnectingMPDClient) (func(library string) (player.Mounter, error), error) {
	usbFolder := viper.GetString("MPDUSBSubfolder")
	method := viper.GetString("MountConfig")
	if err := mounts.CheckMethod(method); err != nil {
		return nil, fmt.Errorf("invalid MountConfig: %w", err)
	}
	return func(library string) (player.Mounter, error) {
		mounter, err := mounts.NewMountManager(mounts.NewMountConfig(library, usbFolder, method), client)
		if err != nil {
			return nil, fmt.Errorf("failed to create mount manager: %w", err)
		}
		return mounter, nil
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

// schedules returns the URI to play at each cron schedule.
func schedules() map[string]string {
	return viper.GetStringMapString("Schedule")
}

// apiConfig returns the web API settings, nil when the API is disabled.
func apiConfig() *api.Config {
	if !viper.GetBool("API.Enabled") {
		return nil
	}
	return &api.Config{
		Bind:   viper.GetString("API.Bind"),
		Port:   viper.GetInt("API.Port"),
		Socket: viper.GetString("API.Socket"),
	}
}
