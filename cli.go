package main

import (
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/b0bbywan/go-mpd-discplayer/cmd"
)

// options are the command-line options. An empty action runs the daemon.
type options struct {
	action  cmd.Action
	version bool
}

// actionFailures are the messages logged when a CLI action fails.
var actionFailures = map[string]string{
	cmd.ActionDiscPlay:   "Failed to start disc playback",
	cmd.ActionDiscStop:   "Failed to stop disc playback",
	cmd.ActionDiscClear:  "Failed to clear disc tracks",
	cmd.ActionDiscEject:  "Failed to eject disc",
	cmd.ActionMountList:  "Failed to list mounts",
	cmd.ActionMountPlay:  "Failed to start USB playback",
	cmd.ActionMountStop:  "Failed to stop USB playback",
	cmd.ActionMountClear: "Failed to clear USB files",
	cmd.ActionMountEject: "Failed to unmount USB storage",
	cmd.ActionStreamPlay: "Failed to play stream",
	cmd.ActionPlay:       "Failed to start playback",
	cmd.ActionPause:      "Failed to pause playback",
	cmd.ActionNext:       "Failed to play the next song",
	cmd.ActionPrevious:   "Failed to play the previous song",
	cmd.ActionStop:       "Failed to stop playback",
	cmd.ActionStatus:     "Failed to read status",
}

// legacyActions maps the deprecated action flags to their command.
var legacyActions = map[string]string{
	"play":  cmd.ActionDiscPlay,
	"stop":  cmd.ActionDiscClear,
	"eject": cmd.ActionDiscEject,
}

var (
	errSeveralActions = errors.New("cannot use --play, --stop and --eject together, choose one")
	errMixedActions   = errors.New("cannot use --play, --stop or --eject with a command")
)

// parseArgs parses the command-line arguments, without the program name.
func parseArgs(fs *flag.FlagSet, args []string) (options, error) {
	var opts options
	legacy := map[string]*bool{}
	for name, action := range legacyActions {
		legacy[name] = fs.Bool(name, false, fmt.Sprintf("Deprecated, same as %q", action))
	}
	device := fs.String("device", "", "Disc device used by disc play and disc eject")
	fs.BoolVar(&opts.version, "version", false, "Print version and exit")
	fs.Usage = func() { usage(fs) }

	if err := fs.Parse(args); err != nil {
		return opts, err
	}

	for name, set := range legacy {
		if !*set {
			continue
		}
		if opts.action.Name != "" {
			return opts, usageError(fs, errSeveralActions)
		}
		opts.action = cmd.Action{Name: legacyActions[name]}
		_, _ = fmt.Fprintf(fs.Output(), "warning: --%s is deprecated, use \"%s %s\"\n",
			name, cmd.AppName, legacyActions[name])
	}
	if opts.action.Name != "" {
		if fs.NArg() > 0 {
			return opts, usageError(fs, errMixedActions)
		}
		if opts.action.Name == cmd.ActionDiscPlay || opts.action.Name == cmd.ActionDiscEject {
			opts.action.Device = *device
		}
		return opts, nil
	}

	if fs.NArg() == 0 {
		return opts, nil
	}
	var err error
	opts.action, err = parseCommand(fs, fs.Args(), *device)
	return opts, err
}

// parseCommand parses a command and its arguments: disc play|stop|clear|eject,
// mount list|play|stop|clear|eject, stream play <url>, play, pause, next,
// previous, stop or status.
func parseCommand(fs *flag.FlagSet, args []string, device string) (cmd.Action, error) {
	switch {
	case len(args) == 1 && slices.Contains([]string{"play", "pause", "next", "previous", "stop", "status"}, args[0]):
		return cmd.Action{Name: args[0]}, nil
	case args[0] == "mount" && len(args) == 2 && args[1] == "list":
		return cmd.Action{Name: cmd.ActionMountList}, nil
	case args[0] == "mount" && len(args) == 3 && slices.Contains([]string{"play", "stop", "clear", "eject"}, args[1]):
		return cmd.Action{Name: "mount " + args[1], Mount: args[2]}, nil
	case args[0] == "stream" && len(args) == 3 && args[1] == "play":
		return cmd.Action{Name: cmd.ActionStreamPlay, URL: args[2]}, nil
	case args[0] == "disc" && len(args) >= 2:
		return parseDisc(fs, args[1], args[2:], device)
	}
	return cmd.Action{}, usageError(fs, fmt.Errorf("invalid command: %s", strings.Join(args, " ")))
}

// parseDisc parses a disc command, play and eject accepting --device.
func parseDisc(fs *flag.FlagSet, name string, args []string, device string) (cmd.Action, error) {
	action := cmd.Action{Name: "disc " + name}
	sub := flag.NewFlagSet(action.Name, fs.ErrorHandling())
	sub.SetOutput(fs.Output())
	sub.Usage = fs.Usage
	switch action.Name {
	case cmd.ActionDiscPlay, cmd.ActionDiscEject:
		action.Device = device
		sub.StringVar(&action.Device, "device", device, "Disc device")
	case cmd.ActionDiscStop, cmd.ActionDiscClear:
	default:
		return action, usageError(fs, fmt.Errorf("invalid command: %s", action.Name))
	}

	if err := sub.Parse(args); err != nil {
		return action, err
	}
	if sub.NArg() > 0 {
		return action, usageError(fs, fmt.Errorf("unexpected argument: %s", sub.Arg(0)))
	}
	return action, nil
}

// usageError prints the usage, then returns err.
func usageError(fs *flag.FlagSet, err error) error {
	fs.Usage()
	return err
}

func usage(fs *flag.FlagSet) {
	_, _ = fmt.Fprintf(fs.Output(), `Usage:
  %[1]s               Run the daemon
  %[1]s <command>     Run a single action and exit
  %[1]s --version     Print version and exit

Commands:
  disc play [--device <device>]    Play the disc
  disc stop                        Stop playback if the disc is playing, the queue is left untouched
  disc clear                       Stop playback if the disc is playing, then remove the disc tracks from the queue
  disc eject [--device <device>]   Clear the disc tracks, then eject the disc
  mount list                       List the USB storages mounted in MPD: name, then storage
  mount play <name>                Play a USB storage
  mount stop <name>                Stop playback if the USB storage is playing, the queue is left untouched
  mount clear <name>               Stop playback if the USB storage is playing, then remove its files from the queue
  mount eject <name>               Clear the USB storage files, then unmount it from MPD
  stream play <url>                Play a URL, a webradio for instance
  play                             Resume playback, or start the queue again after a stop
  pause                            Pause playback, whatever is playing
  next                             Play the next song of the queue
  previous                         Play the previous song of the queue
  stop                             Stop playback, whatever is playing
  status                           Print the playback state and the USB storages mounted in MPD

Options:
  --device <device>   Disc device used by disc play and disc eject (default: the drive holding a disc)
  --version           Print version and exit
  -h, --help          Display this help message

Deprecated options:
  --play    Same as "disc play"
  --stop    Same as "disc clear"
  --eject   Same as "disc eject"
`, cmd.AppName)
}
