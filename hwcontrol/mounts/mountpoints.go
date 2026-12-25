package mounts

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-mpd-discplayer/internal/retry"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
)

const (
	RetryTimeout  = 3 * time.Second
	RetryInterval = 300 * time.Millisecond
)

type MountManager struct {
	config      *MountConfig
	mountPoints *protectedCache
	mounter     Mounter
}

type Mounter interface {
	validate(ctx context.Context, device *udev.Device, mountpoint, target string) (string, error)
	clear(device *udev.Device, target string) (string, error)
}

type MountConfig struct {
	MPDLibraryFolder string
	MPDUSBSubFolder  string
	Method           string
}

func NewMountManager(config *MountConfig, client *mpdplayer.ReconnectingMPDClient) (*MountManager, error) {
	mounter, err := newMounter(config, client)
	if err != nil {
		return nil, fmt.Errorf("failed to create Mounter: %w", err)
	}
	m := &MountManager{
		config:      config,
		mountPoints: newCache(),
		mounter:     mounter,
	}
	populateMountPointCache(m)
	return m, nil
}

func NewMountConfig(base, sub, method string) *MountConfig {
	return &MountConfig{
		MPDLibraryFolder: base,
		MPDUSBSubFolder:  sub,
		Method:           method,
	}
}

// Mount exposes device to MPD and returns its path in the library. It waits
// for the device to be mounted, until ctx ends.
func (m *MountManager) Mount(ctx context.Context, device *udev.Device) (string, error) {
	mountPoint, err := m.FindDevicePathAndCache(ctx, device)
	if err != nil {
		return "", fmt.Errorf("failed to find a mountpoint for %s while mounting: %w", device.Devnode(), err)
	}
	return m.FindRelPath(mountPoint)
}

func (m *MountManager) Unmount(device *udev.Device) (string, error) {
	mountPoint, err := m.SeekMountPointAndClearCache(device)
	if err != nil {
		return "", fmt.Errorf("failed to find a mountpoint for %s while unmounting: %w", device.Devnode(), err)
	}
	return m.FindRelPath(mountPoint)
}

func (m *MountManager) FindRelPath(mountPoint string) (string, error) {
	relPath, err := filepath.Rel(m.config.MPDLibraryFolder, mountPoint)
	if err != nil {
		return "", fmt.Errorf("found mountpoint %s not in MPDLibraryFolder: %w", mountPoint, err)
	}
	return relPath, nil
}

func (m *MountManager) SeekMountPointAndClearCache(device *udev.Device) (string, error) {
	defer m.mountPoints.RemoveCache(device.Devnode())
	if m.config.Method == "mpd" {
		return m.unmountMPD(device)
	}
	return m.unmountOS(device)
}

func (m *MountManager) unmountMPD(device *udev.Device) (string, error) {
	return m.mounter.clear(device, "")
}

func (m *MountManager) unmountOS(device *udev.Device) (string, error) {
	mountPoint, err := m.seekMountPointWithCacheFallback(device.Devnode())
	if err != nil {
		return "", fmt.Errorf("unknown device %s: %w", device.Devnode(), err)
	}

	if strings.HasPrefix(mountPoint, m.config.MPDLibraryFolder) {
		return mountPoint, nil
	}

	if mountPoint, err = m.mounter.clear(device, mountPoint); err != nil {
		return "", fmt.Errorf("failed to unmount: %w", err)
	}
	return mountPoint, nil
}

func (m *MountManager) FindDevicePathAndCache(ctx context.Context, device *udev.Device) (string, error) {
	if m.config.Method == "mpd" {
		return m.mountMPD(ctx, device)
	}
	return m.mountOS(ctx, device)
}

func (m *MountManager) mountMPD(ctx context.Context, device *udev.Device) (string, error) {
	validatedPath, err := m.mounter.validate(ctx, device, "", "")
	if err != nil {
		return "", fmt.Errorf("mounter validation failed: %w", err)
	}
	m.mountPoints.AddCache(device.Devnode(), validatedPath)
	return validatedPath, nil
}

func (m *MountManager) mountOS(ctx context.Context, device *udev.Device) (string, error) {
	devnode := device.Devnode()
	mountPoint, err := m.findMountPointWithRetry(ctx, devnode, RetryTimeout, RetryInterval)
	if err != nil {
		return "", fmt.Errorf("error finding mountpoint for device %s: %w", devnode, err)
	}
	m.mountPoints.AddCache(devnode, mountPoint)

	if strings.HasPrefix(mountPoint, m.config.MPDLibraryFolder) {
		return mountPoint, nil
	}

	target := generateTarget(m.config, mountPoint)
	validatedPath, err := m.mounter.validate(ctx, device, mountPoint, target)
	if err != nil {
		return "", fmt.Errorf("mounter validation failed: %w", err)
	}
	return validatedPath, nil
}

func (m *MountManager) findMountPointWithRetry(ctx context.Context, device string, timeout, interval time.Duration) (string, error) {
	var mountPoint string
	if err := retry.Until(ctx, timeout, interval, func() error {
		var err error
		if mountPoint, err = seekMountPoint(device); err != nil {
			log.Printf("Polling for %s mount point...", device)
		}
		return err
	}); err != nil {
		return "", fmt.Errorf("device %s not found within timeout: %w", device, err)
	}
	m.mountPoints.AddCache(device, mountPoint)
	return mountPoint, nil
}

func (m *MountManager) seekMountPointWithCacheFallback(device string) (string, error) {
	if mountPoint, err := seekMountPoint(device); err == nil {
		return mountPoint, nil
	}
	if path, err := m.mountPoints.GetCache(device); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("failed to find %s in mount file and cache", device)
}

// CheckMethod fails unless method is a way to expose the devices to MPD.
func CheckMethod(method string) error {
	switch method {
	case "symlink", "mpd":
		return nil
	default:
		return fmt.Errorf("unsupported mount type: %s", method)
	}
}

func newMounter(config *MountConfig, client *mpdplayer.ReconnectingMPDClient) (Mounter, error) {
	if err := CheckMethod(config.Method); err != nil {
		return nil, err
	}
	if config.Method == "symlink" {
		return newSymlinkFinder(config.MPDLibraryFolder, config.MPDUSBSubFolder), nil
	}
	return newMpdFinder(client, config.MPDLibraryFolder)
}

func seekMountPoint(device string) (string, error) {
	var mountPoint string
	mountPointSeeker := func(d, mp string) {
		if d == device {
			mountPoint = mp
			return
		}
	}

	if err := readMountsFile(mountPointSeeker); err != nil {
		return "", fmt.Errorf("failed to seek mount point %s: %w", device, err)
	}

	if mountPoint == "" {
		return "", fmt.Errorf("device %s not found", device)
	}
	return mountPoint, nil
}

func populateMountPointCache(m *MountManager) {
	if err := readMountsFile(func(device, mountPoint string) {
		if isRemovableNode(device, mountPoint) {
			m.mountPoints.AddCache(device, mountPoint)
		}
	}); err != nil {
		log.Printf("Failed to populate mount point cache: %v", err)
	}
}
