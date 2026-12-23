package detect

import (
	"log"

	"github.com/jochenvg/go-udev"
)

type DiscDevice struct {
	path string
	udev *udev.Device
}

func (d *DiscDevice) Path() string {
	return d.path
}

func (d *DiscDevice) Kind() DeviceKind {
	return DeviceDisc
}

func (d *DiscDevice) Udev() *udev.Device {
	return d.udev
}

func (d *DiscDevice) DetectEvent() EventType {
	if !checkDiscChange(d.Udev().Action()) {
		return InvalidEvent
	}
	if onRemoveDiscChecker(d.Udev()) {
		return DeviceRemoved
	}
	if onAddDiscChecker(d.Udev()) {
		return DeviceAdded
	}
	return InvalidEvent
}

// onRemoveDiscChecker checks if the drive was unplugged or its disc ejected.
func onRemoveDiscChecker(device *udev.Device) bool {
	return discRemoved(device.Action(), device.PropertyValue("DISK_MEDIA_CHANGE"), device.PropertyValue("ID_CDROM_MEDIA"))
}

// discRemoved tells a removal from the action and the media properties of an
// event. An eject is a media change leaving the drive without media, whatever
// ejected the disc. DISK_EJECT_REQUEST is not used: drives ignoring the tray
// lock never send it, and udev ejects the others, which then send that media
// change.
func discRemoved(action, mediaChange, media string) bool {
	if action == EventRemove {
		return true
	}
	return action == EventChange && mediaChange == "1" && media == ""
}

// onAddDiscChecker verifies that the inserted disc has audio tracks.
func onAddDiscChecker(device *udev.Device) bool {
	if device.Action() == EventRemove {
		return false
	}
	return hasAudioTracks(device)
}

func hasAudioTracks(device *udev.Device) bool {
	trackCount := device.PropertyValue("ID_CDROM_MEDIA_TRACK_COUNT_AUDIO")
	return trackCount != ""
}

// discPreChecker ensures the device is valid and matches the target device.
func discPreChecker(device *udev.Device) bool {
	if device == nil ||
		device.PropertyValue("ID_CDROM") != "1" ||
		device.PropertyValue("ID_FS_TYPE") != "" {
		return false
	}
	return true
}

// checkDiscChange validates that the action is handled.
func checkDiscChange(action string) bool {
	if action == EventChange || action == EventRemove || action == EventAdd {
		return true
	}
	log.Printf("Unhandled action: %s\n", action)
	return false
}
