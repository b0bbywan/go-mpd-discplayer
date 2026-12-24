package cmd

import (
	"context"
	"log"
	"sync"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/tuner"
	"github.com/b0bbywan/go-mpd-discplayer/ui"
)

// RunDaemon plays the devices plugged in and the schedules, and serves the web
// API, until ctx is done. cancel ends ctx: a daemon that cannot detect the
// devices stops. NewPlayer has read the config it uses.
func RunDaemon(ctx context.Context, cancel context.CancelFunc, p *player.Player) {
	scheduler := newScheduler(newSchedulerUris(p, schedules()))
	scheduler.Start()
	defer scheduler.Close()

	discFile, err := state.RuntimeDiscFile(AppName)
	if err != nil {
		log.Printf("warning: the disc is not kept across restarts: %v", err)
	}
	tu := tuner.New(ctx, p, webradioDirectories(), discFile)
	defer tu.Close()

	events := make(chan detect.DeviceEvent)
	var detection sync.WaitGroup
	defer detection.Wait()
	detection.Go(func() {
		defer close(events)
		if err := detect.NewUdevDetector().Run(ctx, events); err != nil {
			log.Printf("Failed to run udev detector: %s", err)
			cancel()
		}
	})

	tu.Start(events)
	apiDone := runAPI(ctx, tu)

	<-ctx.Done()
	<-apiDone
}

// runAPI serves the web API and the web UI until ctx is done, when the API is
// enabled. The returned channel is closed once the server has shut down.
func runAPI(ctx context.Context, tu *tuner.Tuner) <-chan struct{} {
	done := make(chan struct{})
	cfg := apiConfig()
	if cfg == nil {
		close(done)
		return done
	}
	server := api.NewServer(*cfg, tu)
	ui.New(tu).RegisterRoutes(server)
	go func() {
		defer close(done)
		if err := server.Run(ctx); err != nil {
			log.Printf("Web API disabled: %v", err)
		}
	}()
	return done
}
