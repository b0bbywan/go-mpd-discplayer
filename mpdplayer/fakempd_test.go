package mpdplayer

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMount struct {
	mount, storage string
}

// fakeMPD is a minimal in-memory MPD server speaking the text protocol. It
// keeps the state the operations under test rely on and records every command.
type fakeMPD struct {
	mu        sync.Mutex
	queue     []string
	current   int // index in queue, -1 when nothing is playing
	mounts    []fakeMount
	neighbors []string
	commands  []string
	// playlists maps a playlist path to its songs, for load
	playlists map[string][]string
	// refuseLocal makes load refuse absolute paths, as MPD does over TCP
	refuseLocal bool
	// lastLoaded is the last playlist loaded, cleared by clear as MPD does
	lastLoaded string
	// songTags maps a song file to its tags, for playlistinfo
	songTags map[string]map[string]string
	// updating is the number of status calls that still report a database update
	updating int
	// onStatus, when set, is called on each status
	onStatus func()
	// failUpdate makes the database update fail
	failUpdate bool
	// restartOnStatus makes the next status call close the connection and end
	// the database update, as a restart of MPD does
	restartOnStatus bool
	// tags, elapsed and duration describe the current song
	tags              map[string]string
	elapsed, duration string
	// noStorage makes MPD run without storage, as a proxy database setup
	// without music_directory does
	noStorage bool
	// refuseConfig makes config fail, as MPD does over TCP
	refuseConfig bool
	// noFolders makes config tell no folder
	noFolders bool
	// refuseIdle makes idle fail, as MPD does without the read permission
	refuseIdle bool
	// pictures and covers map a song file to its embedded picture, for
	// readpicture, and to the image of its folder, for albumart
	pictures, covers map[string][]byte
	// refuseCovers makes readpicture and albumart fail
	refuseCovers bool
	// noBinaryLimit makes binarylimit unknown, as in MPD before 0.22.4
	noBinaryLimit bool
	// changed sends a subsystem change to one connection waiting in idle
	changed chan string
	conns   map[net.Conn]bool
}

func newFakeMPD() *fakeMPD {
	return &fakeMPD{current: -1, changed: make(chan string), conns: map[net.Conn]bool{}}
}

// addr starts serving f on a local TCP port and returns its address.
func (f *fakeMPD) addr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return ln.Addr().String()
}

// dropConns closes every open connection, as an MPD restart would.
func (f *fakeMPD) dropConns() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for conn := range f.conns {
		_ = conn.Close()
	}
}

// start serves f on a local TCP port and returns a client connected to it.
func (f *fakeMPD) start(t *testing.T) *ReconnectingMPDClient {
	t.Helper()
	conn, err := NewMPDConnection("tcp", f.addr(t), time.Second, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	client := NewReconnectingMPDClient(context.Background(), conn)
	t.Cleanup(client.Disconnect)
	return client
}

func (f *fakeMPD) serve(conn net.Conn) {
	f.mu.Lock()
	f.conns[conn] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.conns, conn)
		f.mu.Unlock()
		_ = conn.Close()
	}()
	if _, err := io.WriteString(conn, "OK MPD 0.24.0\n"); err != nil {
		return
	}

	// Lines are read apart, so that a noidle reaches a connection waiting in idle
	lines := make(chan string)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	for line := range lines {
		if line == "close" {
			return
		}
		if line == "noidle" {
			// Out of idle, MPD ignores noidle and sends no response
			continue
		}
		res := f.handle(line)
		if res == "" {
			return
		}
		if name, _ := parseCommand(line); name == "idle" && !f.refuseIdle {
			select {
			case sub := <-f.changed:
				res = "changed: " + sub + "\nOK\n"
			case l, ok := <-lines:
				if !ok {
					return
				}
				if l != "noidle" {
					res = "ACK [5@0] {} only noidle is allowed in idle\n"
				}
			}
		}
		if _, err := io.WriteString(conn, res); err != nil {
			return
		}
	}
}

func (f *fakeMPD) handle(line string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, line)

	name, args := parseCommand(line)
	switch name {
	case "config":
		if f.refuseConfig {
			return "ACK [4@0] {config} Command only permitted to local clients\n"
		}
		if f.noFolders {
			return "OK\n"
		}
		return "music_directory: /music\nplaylist_directory: /playlists\nOK\n"
	case "clear":
		f.queue, f.current, f.lastLoaded = nil, -1, ""
	case "add":
		f.queue = append(f.queue, args[0])
	case "load":
		if f.refuseLocal && strings.HasPrefix(args[0], "/") {
			return "ACK [4@0] {load} Access to local files via TCP is not allowed\n"
		}
		songs, ok := f.playlists[args[0]]
		if !ok {
			return "ACK [50@0] {load} No such playlist\n"
		}
		if len(args) > 1 {
			var start, end int
			if _, err := fmt.Sscanf(args[1], "%d:%d", &start, &end); err != nil || end > len(songs) {
				return "ACK [2@0] {load} Bad song index\n"
			}
			songs = songs[start:end]
		}
		f.queue = append(f.queue, songs...)
		f.lastLoaded = args[0]
	case "play":
		if len(f.queue) > 0 {
			f.current = 0
		}
	case "pause", "next", "previous":
		if f.current < 0 && name != "pause" {
			return fmt.Sprintf("ACK [55@0] {%s} Not playing\n", name)
		}
	case "stop":
		f.current = -1
	case "currentsong":
		if f.current < 0 {
			return "OK\n"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "file: %s\nPos: %d\n", f.queue[f.current], f.current)
		for k, v := range f.tags {
			fmt.Fprintf(&b, "%s: %s\n", k, v)
		}
		return b.String() + "OK\n"
	case "playlistinfo":
		var b strings.Builder
		for i, file := range f.queue {
			fmt.Fprintf(&b, "file: %s\n", file)
			for k, v := range f.songTags[file] {
				fmt.Fprintf(&b, "%s: %s\n", k, v)
			}
			fmt.Fprintf(&b, "Pos: %d\n", i)
		}
		return b.String() + "OK\n"
	case "delete":
		start, end, err := parseRange(args[0])
		if err != nil || start > end || end > len(f.queue) {
			return "ACK [2@0] {delete} Bad song index\n"
		}
		f.queue = append(f.queue[:start:start], f.queue[end:]...)
	case "status":
		if f.onStatus != nil {
			f.onStatus()
		}
		if f.restartOnStatus {
			f.restartOnStatus, f.updating = false, 0
			return ""
		}
		if f.updating > 0 {
			f.updating--
			return fmt.Sprintf("playlistlength: %d\nupdating_db: 1\nOK\n", len(f.queue))
		}
		var b strings.Builder
		if f.lastLoaded != "" {
			fmt.Fprintf(&b, "lastloadedplaylist: %s\n", f.lastLoaded)
		}
		if f.current < 0 {
			fmt.Fprintf(&b, "state: stop\nplaylistlength: %d\n", len(f.queue))
			return b.String() + "OK\n"
		}
		fmt.Fprintf(&b, "state: play\nplaylistlength: %d\nsong: %d\n", len(f.queue), f.current)
		if f.elapsed != "" {
			fmt.Fprintf(&b, "elapsed: %s\n", f.elapsed)
		}
		if f.duration != "" {
			fmt.Fprintf(&b, "duration: %s\n", f.duration)
		}
		return b.String() + "OK\n"
	case "update":
		if f.failUpdate {
			return "ACK [50@0] {update} No such directory\n"
		}
		return "updating_db: 1\nOK\n"
	case "idle":
		if f.refuseIdle {
			return "ACK [4@0] {idle} you don't have permission for \"idle\"\n"
		}
		// answered by serve, once a change comes or the client sends noidle
	case "listmounts":
		if f.noStorage {
			return "ACK [50@0] {listmounts} No database\n"
		}
		var b strings.Builder
		for _, m := range f.mounts {
			fmt.Fprintf(&b, "mount: %s\nstorage: %s\n", m.mount, m.storage)
		}
		return b.String() + "OK\n"
	case "binarylimit":
		if f.noBinaryLimit {
			return "ACK [5@0] {} unknown command \"binarylimit\"\n"
		}
	case "readpicture", "albumart":
		if f.refuseCovers {
			return fmt.Sprintf("ACK [4@0] {%s} you don't have permission for %q\n", name, name)
		}
		if name == "albumart" {
			image, ok := f.covers[args[0]]
			if !ok {
				return "ACK [50@0] {albumart} No file exists\n"
			}
			return binaryChunk(image, args[1])
		}
		image, ok := f.pictures[args[0]]
		if !ok {
			return "OK\n"
		}
		return binaryChunk(image, args[1])
	case "listneighbors":
		var b strings.Builder
		for _, n := range f.neighbors {
			fmt.Fprintf(&b, "neighbor: %s\nname: %s\n", n, n)
		}
		return b.String() + "OK\n"
	case "mount":
		for _, m := range f.mounts {
			if m.mount == args[0] {
				return "ACK [56@0] {mount} Mount point busy\n"
			}
		}
		f.mounts = append(f.mounts, fakeMount{args[0], args[1]})
	case "unmount":
		for i, m := range f.mounts {
			if m.mount == args[0] {
				f.mounts = append(f.mounts[:i:i], f.mounts[i+1:]...)
				return "OK\n"
			}
		}
		return "ACK [50@0] {unmount} Not a mount point\n"
	default:
		return fmt.Sprintf("ACK [5@0] {} unknown command %q\n", name)
	}
	return "OK\n"
}

// binaryChunk is the response holding the part of data from offset, of
// coverChunkSize at most.
func binaryChunk(data []byte, offset string) string {
	start, err := strconv.Atoi(offset)
	if err != nil || start > len(data) {
		return "ACK [2@0] {} Bad file offset\n"
	}
	chunk := data[start:min(start+coverChunkSize, len(data))]
	return fmt.Sprintf("size: %d\nbinary: %d\n%s\nOK\n", len(data), len(chunk), chunk)
}

// sent returns the commands received so far, without the quotes around arguments.
func (f *fakeMPD) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.commands))
	for i, c := range f.commands {
		name, args := parseCommand(c)
		out[i] = strings.Join(append([]string{name}, args...), " ")
	}
	return out
}

// parseCommand splits an MPD command line into its name and unquoted arguments.
func parseCommand(line string) (string, []string) {
	var tokens []string
	var cur strings.Builder
	inQuotes, escaped, hasToken := false, false, false
	for _, c := range line {
		switch {
		case escaped:
			cur.WriteRune(c)
			escaped = false
		case c == '\\' && inQuotes:
			escaped = true
		case c == '"':
			inQuotes = !inQuotes
			hasToken = true
		case c == ' ' && !inQuotes:
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(c)
			hasToken = true
		}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	if len(tokens) == 0 {
		return "", nil
	}
	return tokens[0], tokens[1:]
}

// parseRange parses "N" or "START:END" into a half-open range.
func parseRange(s string) (int, int, error) {
	if before, after, ok := strings.Cut(s, ":"); ok {
		start, err := strconv.Atoi(before)
		if err != nil {
			return 0, 0, err
		}
		end, err := strconv.Atoi(after)
		return start, end, err
	}
	n, err := strconv.Atoi(s)
	return n, n + 1, err
}
