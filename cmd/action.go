package cmd

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/tuner"
)

// CLI action names, the commands typed after the program name.
const (
	ActionDiscPlay   = "disc play"
	ActionDiscStop   = "disc stop"
	ActionDiscClear  = "disc clear"
	ActionDiscEject  = "disc eject"
	ActionMountList  = "mount list"
	ActionMountPlay  = "mount play"
	ActionMountStop  = "mount stop"
	ActionMountClear = "mount clear"
	ActionMountEject = "mount eject"
	ActionStreamPlay = "stream play"
	ActionPlay       = "play"
	ActionPause      = "pause"
	ActionNext       = "next"
	ActionPrevious   = "previous"
	ActionStop       = "stop"
	ActionStatus     = "status"
)

// Action is a CLI action. Device is the drive used by disc play and eject,
// Mount the USB storage of the mount actions, URL the stream played by
// stream play.
type Action struct {
	Name   string
	Device string
	Mount  string
	URL    string
}

// ExecuteAction runs a CLI action with p, writing its output, if any, to out.
func ExecuteAction(ctx context.Context, p *player.Player, out io.Writer, action Action) error {
	switch action.Name {
	case ActionDiscPlay:
		return playDisc(ctx, p, action.Device)
	case ActionDiscStop:
		return p.StopDisc()
	case ActionDiscClear:
		return p.ClearDisc()
	case ActionDiscEject:
		return p.EjectDisc(action.Device)
	case ActionMountList:
		return printMounts(p, out)
	case ActionMountPlay, ActionMountStop, ActionMountClear, ActionMountEject:
		return executeMountAction(ctx, p, action)
	case ActionStreamPlay:
		return p.PlayStream(action.URL)
	case ActionPlay:
		return p.Play()
	case ActionPause:
		return p.Pause()
	case ActionNext:
		return p.Next()
	case ActionPrevious:
		return p.Previous()
	case ActionStop:
		return p.Stop()
	case ActionStatus:
		return printStatus(p, out)
	default:
		return fmt.Errorf("unknown action: %s", action.Name)
	}
}

// playDisc plays the disc in drive with a Tuner of its own. It has no disc
// file: the one of the daemon is left alone.
func playDisc(ctx context.Context, p *player.Player, drive string) error {
	tu := tuner.New(ctx, p, nil, "")
	defer tu.Close()
	if err := tu.Setup(); err != nil {
		return err
	}
	return tu.PlayDisc(drive)
}

// executeMountAction runs an action on a USB storage, once MPD has told it is
// mounted.
func executeMountAction(ctx context.Context, p *player.Player, action Action) error {
	if err := p.CheckMount(action.Mount); err != nil {
		return err
	}
	switch action.Name {
	case ActionMountPlay:
		return p.PlayMount(ctx, action.Mount)
	case ActionMountStop:
		return p.StopMount(action.Mount)
	case ActionMountClear:
		return p.ClearMount(action.Mount)
	default:
		return p.EjectMount(action.Mount)
	}
}

// printMounts writes the USB storages mounted in MPD, one per line: the
// name, then the storage.
func printMounts(p *player.Player, out io.Writer) error {
	mounts, err := p.Mounts()
	if err != nil {
		return err
	}
	for _, m := range mounts {
		if _, err := fmt.Fprintf(out, "%s\t%s\n", m.Name, m.Storage); err != nil {
			return err
		}
	}
	return nil
}

// printStatus writes the playback state, one "key: value" per line with the
// keys of GET /player/status, leaving out what is missing, then one
// "mounts: name<TAB>storage" line per USB storage mounted in MPD.
func printStatus(p *player.Player, out io.Writer) error {
	st, err := p.Status()
	if err != nil {
		return err
	}
	pb := st.Playback
	lines := [][2]string{
		{"state", pb.State},
		{"source", pb.Source},
		{"mount", pb.Mount},
		{"title", pb.Title},
		{"artist", pb.Artist},
		{"album", pb.Album},
		{"name", pb.Name},
		{"url", pb.URL},
		{"position", formatPosition(pb.Position)},
		{"length", strconv.Itoa(pb.Length)},
		{"elapsed", formatSeconds(pb.Elapsed)},
		{"duration", formatSeconds(pb.Duration)},
	}
	for _, m := range st.Mounts {
		lines = append(lines, [2]string{"mounts", m.Name + "\t" + m.Storage})
	}
	for _, l := range lines {
		if l[1] == "" {
			continue
		}
		if _, err := fmt.Fprintf(out, "%s: %s\n", l[0], l[1]); err != nil {
			return err
		}
	}
	return nil
}

// formatPosition and formatSeconds format a status number, "" when missing.
func formatPosition(pos int) string {
	if pos == 0 {
		return ""
	}
	return strconv.Itoa(pos)
}

func formatSeconds(s *float64) string {
	if s == nil {
		return ""
	}
	return strconv.FormatFloat(*s, 'f', -1, 64)
}
