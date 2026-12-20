package mpdplayer

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fhs/gompd/v2/mpd"
)

// Playback sources, told from the path of the current song.
const (
	SourceDisc    = "disc"
	SourceMount   = "mount"
	SourceStream  = "stream"
	SourceLibrary = "library"
)

// Playback is the MPD playback state and the song it is on.
type Playback struct {
	At       time.Time // when the state was read, the time Elapsed stands for
	State    string    // play, pause or stop
	Source   string    // one of the Source constants, "" without a current song
	Mount    string    // name of the USB storage the song is on, for SourceMount
	Title    string    // tags of the current song, "" when missing
	Artist   string    // the album artist when the song has no artist, as with a disc CUE file
	Album    string
	Name     string   // stream name, sent by webradios
	URL      string   // stream URL, for SourceStream
	File     string   // path of the current song in MPD, "" without one
	Modified string   // when the file of the current song was last modified, as MPD gives it
	Position int      // position of the current song in the queue from 1, 0 without a current song
	Length   int      // number of songs in the queue
	Elapsed  *float64 // seconds played in the current song, nil without a current song
	Duration *float64 // length of the current song in seconds, nil when unknown, for a stream
}

// Starting tells whether MPD plays the current song without having started it
// yet: a disc spins up for several seconds. Elapsed stays 0 until then, so the
// time since At is not time played.
func (pb Playback) Starting() bool {
	return pb.State == "play" && pb.Elapsed != nil && *pb.Elapsed == 0
}

// Status is the playback state and the USB storages mounted in MPD.
type Status struct {
	Playback Playback
	Mounts   []Mount
}

// Status reads the playback state, the current song and the USB mounts.
func (rc *ReconnectingMPDClient) Status() (Status, error) {
	var st Status
	err := rc.execute(func(client *mpd.Client) error {
		mounts, err := usbMounts(client)
		if err != nil {
			return err
		}
		pb, err := rc.readPlayback(client, mounts)
		if err != nil {
			return err
		}
		st = Status{Playback: pb, Mounts: mounts}
		return nil
	})
	return st, err
}

// Playback reads the playback state and the current song, without asking
// MPD for its mounts: mounts are the USB storages mounted in MPD, telling the
// songs played from them.
func (rc *ReconnectingMPDClient) Playback(mounts []Mount) (Playback, error) {
	var pb Playback
	err := rc.execute(func(client *mpd.Client) error {
		var err error
		pb, err = rc.readPlayback(client, mounts)
		return err
	})
	return pb, err
}

func (rc *ReconnectingMPDClient) readPlayback(client *mpd.Client, mounts []Mount) (Playback, error) {
	at := time.Now()
	status, err := client.Status()
	if err != nil {
		return Playback{}, fmt.Errorf("failed to get MPD status: %w", err)
	}
	song, err := client.CurrentSong()
	if err != nil {
		return Playback{}, fmt.Errorf("failed to get current song: %w", err)
	}
	return newPlayback(at, status, song, rc.DiscPrefixes(), mounts), nil
}

func newPlayback(at time.Time, status, song mpd.Attrs, discPrefixes []string, mounts []Mount) Playback {
	file := song["file"]
	pb := Playback{
		At:       at,
		State:    status["state"],
		Title:    song["Title"],
		Artist:   cmp.Or(song["Artist"], song["AlbumArtist"]),
		Album:    song["Album"],
		Name:     song["Name"],
		File:     file,
		Modified: song["Last-Modified"],
		Length:   atoi(status["playlistlength"]),
		Elapsed:  optionalFloat(status, "elapsed"),
		Duration: optionalFloat(status, "duration"),
	}
	if pos, ok := status["song"]; ok && file != "" {
		pb.Position = atoi(pos) + 1
	}
	pb.Source, pb.Mount = songSource(file, discPrefixes, mounts)
	if pb.Source == SourceStream {
		pb.URL = file
	}
	return pb
}

// songSource tells where file comes from: a disc, a USB storage (along with
// its name), a stream or the MPD library.
func songSource(file string, discPrefixes []string, mounts []Mount) (source, mount string) {
	switch {
	case file == "":
		return "", ""
	case hasAnyPrefix(file, discPrefixes):
		return SourceDisc, ""
	case strings.Contains(file, "://"):
		return SourceStream, ""
	}
	for _, m := range mounts {
		if strings.HasPrefix(file, MountPrefix(m.Name)) {
			return SourceMount, m.Name
		}
	}
	return SourceLibrary, ""
}

// atoi reads an MPD number, 0 when missing.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// optionalFloat reads the MPD number under key, nil when missing.
func optionalFloat(attrs mpd.Attrs, key string) *float64 {
	f, err := strconv.ParseFloat(attrs[key], 64)
	if err != nil {
		return nil
	}
	return &f
}

// QueuedDisc is the disc as MPD has it in the queue.
type QueuedDisc struct {
	CuePath string // last playlist loaded, as it was given to MPD: one of CueURIs when the disc was loaded from its CUE sheet
	Album   string // tags of the first disc track
	Artist  string // the album artist, the PERFORMER of the CUE sheet
	Date    string
	Genre   string
	Tracks  []string // titles of the disc tracks, in queue order
}

// QueuedDisc reads the disc tracks of the queue and the last playlist loaded.
func (rc *ReconnectingMPDClient) QueuedDisc() (QueuedDisc, error) {
	var qd QueuedDisc
	err := rc.execute(func(client *mpd.Client) error {
		status, err := client.Status()
		if err != nil {
			return fmt.Errorf("failed to get MPD status: %w", err)
		}
		songs, err := client.PlaylistInfo(-1, -1)
		if err != nil {
			return fmt.Errorf("failed to fetch MPD playlist: %w", err)
		}
		qd = newQueuedDisc(status["lastloadedplaylist"], songs, rc.DiscPrefixes())
		return nil
	})
	return qd, err
}

func newQueuedDisc(cuePath string, songs []mpd.Attrs, discPrefixes []string) QueuedDisc {
	qd := QueuedDisc{CuePath: cuePath}
	for _, song := range songs {
		if !checkSongPath(song, discPrefixes) {
			continue
		}
		if qd.Tracks == nil {
			qd.Album = song["Album"]
			qd.Artist = cmp.Or(song["AlbumArtist"], song["Artist"])
			qd.Date = song["Date"]
			qd.Genre = song["Genre"]
		}
		qd.Tracks = append(qd.Tracks, song["Title"])
	}
	return qd
}
