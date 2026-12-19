package cmd

import (
	"context"
	"fmt"
	"log"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
)

// Handler defines a stateless handler capable of handling one type of  device.
type Handler interface {
	// Handles returns true if the handler can handle that type of device
	Handles(kind detect.DeviceKind) bool
	OnAdd(ctx context.Context, dev detect.Device) error
	OnRemove(ctx context.Context, dev detect.Device) error
	// OnPresent handles a device already plugged in at startup
	OnPresent(ctx context.Context, dev detect.Device) error
}

type BasicHandler struct {
	kind detect.DeviceKind
	// processFunc est défini par l’utilisateur
	processAdd     func(context.Context, detect.Device) error
	processRemove  func(context.Context, detect.Device) error
	processPresent func(context.Context, detect.Device) error
}

func (h *BasicHandler) Handles(kind detect.DeviceKind) bool {
	return h.kind == kind
}

func (h *BasicHandler) OnAdd(ctx context.Context, dev detect.Device) error {
	if h.processAdd != nil {
		return h.processAdd(ctx, dev)
	}
	return nil
}

func (h *BasicHandler) OnRemove(ctx context.Context, dev detect.Device) error {
	if h.processRemove != nil {
		return h.processRemove(ctx, dev)
	}
	return nil
}

func (h *BasicHandler) OnPresent(ctx context.Context, dev detect.Device) error {
	if h.processPresent != nil {
		return h.processPresent(ctx, dev)
	}
	return nil
}

// Handler Constructor
func NewBasicHandler(kind detect.DeviceKind,
	processAdd, processRemove, processPresent func(context.Context, detect.Device) error) *BasicHandler {

	return &BasicHandler{
		kind:           kind,
		processAdd:     processAdd,
		processRemove:  processRemove,
		processPresent: processPresent,
	}
}

func (t *Tuner) newDiscHandler() {
	discHandler := NewBasicHandler(
		detect.DeviceDisc,
		// processAdd
		func(ctx context.Context, dev detect.Device) error {
			if err := t.playDisc(ctx, dev.Path()); err != nil {
				return fmt.Errorf("[%s] Error starting %s playback: %w", detect.DeviceDisc, dev.Path(), err)
			}
			return nil
		},
		// processRemove
		func(ctx context.Context, dev detect.Device) error {
			if err := t.removeDisc(dev.Path()); err != nil {
				return fmt.Errorf("[%s] %s removed: %w", detect.DeviceDisc, dev.Path(), err)
			}
			return nil
		},
		// processPresent: keep the disc in the state, no autoplay at startup
		func(ctx context.Context, dev detect.Device) error {
			if err := t.presentDisc(ctx, dev.Path()); err != nil {
				return fmt.Errorf("[%s] Error reading %s at startup: %w", detect.DeviceDisc, dev.Path(), err)
			}
			return nil
		},
	)

	t.handlers = append(t.handlers, discHandler)
}

func (t *Tuner) newUSBHandler() {
	usbHandler := NewBasicHandler(
		detect.DeviceUSB,
		// processAdd
		func(ctx context.Context, dev detect.Device) error {
			ctx, relPath, err := t.mountUSB(ctx, dev)
			if err != nil {
				return err
			}
			t.refreshMounts()
			if err = t.player.Client.StartUSBPlayback(t.plays.context(ctx, relPath), relPath); err != nil {
				return fmt.Errorf("[%s] Error starting %s:%s USB playback: %w", detect.DeviceUSB, dev.Path(), relPath, err)
			}
			return nil
		},
		// processRemove
		func(ctx context.Context, dev detect.Device) error {
			relPath, err := t.player.Mounter.Unmount(dev.Udev())
			t.refreshMounts()
			if err != nil {
				return fmt.Errorf("[%s] Error getting mount point for %s: %w", detect.DeviceUSB, dev.Path(), err)
			}
			// A mount played from the web API may have a context of its own, out
			// of the one of dev: when it was ejected, then mounted again in MPD
			t.adds.cancel(relPath)
			if err = t.player.Client.StopAndRemove(relPath); err != nil {
				return fmt.Errorf("[%s] Error stopping %s USB playback: %w", detect.DeviceUSB, dev.Path(), err)
			}
			return nil
		},
		// processPresent: mount and refresh the library, without touching the queue
		func(ctx context.Context, dev detect.Device) error {
			_, relPath, err := t.mountUSB(ctx, dev)
			if err != nil {
				return err
			}
			t.refreshMounts()
			if err = t.player.Client.UpdateDB(relPath); err != nil {
				return fmt.Errorf("[%s] Error updating database for %s:%s: %w", detect.DeviceUSB, dev.Path(), relPath, err)
			}
			log.Printf("[%s] %s available at %s", detect.DeviceUSB, dev.Path(), relPath)
			return nil
		},
	)

	t.handlers = append(t.handlers, usbHandler)
}

// mountUSB exposes dev to MPD and returns its path in the library, with the
// context of the mount: it ends with ctx, or when the mount is ejected from the
// web API, dev still plugged in.
func (t *Tuner) mountUSB(ctx context.Context, dev detect.Device) (context.Context, string, error) {
	relPath, err := t.player.Mounter.Mount(ctx, dev.Udev())
	if err != nil {
		return nil, "", fmt.Errorf("[%s] Error getting mount point for %s: %w", detect.DeviceUSB, dev.Path(), err)
	}
	return t.adds.context(ctx, relPath), relPath, nil
}
