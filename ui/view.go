package ui

import (
	"cmp"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// playerView is the song MPD is on, and what can be done with it.
type playerView struct {
	Offline bool   // MPD cannot be reached
	Empty   bool   // no current song
	Source  string // name of the source, for its icon
	Icon    string // icon of the source
	Mount   string // of a song on a USB storage
	Cover   string // URL, "" without one
	Title   string
	// Position is the one in the queue of a disc track without a title,
	// shown in its place.
	Position int
	Details  string // artist and album

	Playing bool
	Stopped bool
	Skip    bool // there are other songs to play in the queue

	Webradio string // id of the webradio of a stream, "" once stopped
	Live     bool   // a stream, without progress
	Progress *progressView
}

// progressView is how far the song is. The page moves it on by itself while it
// is Ticking, from the moment it gets it: the clocks of the player and of the
// browser may differ.
type progressView struct {
	Position int // in the queue
	Length   int // of the queue
	Elapsed  float64
	Duration float64 // 0 when unknown
	Starting bool    // playing without sound yet, a disc spinning up
	Ticking  bool
}

// Percent is how much of the song is played, 0 when its duration is unknown.
func (p progressView) Percent() float64 {
	if p.Duration <= 0 {
		return 0
	}
	return 100 * p.Elapsed / p.Duration
}

func (p progressView) ElapsedText() string { return formatTime(p.Elapsed) }

// DurationText is "" when the duration is unknown.
func (p progressView) DurationText() string {
	if p.Duration <= 0 {
		return ""
	}
	return formatTime(p.Duration)
}

func formatTime(seconds float64) string {
	s := int(seconds)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// newPlayerView is the view of the playback of st, as it is at now.
func newPlayerView(st state.State, now time.Time) playerView {
	pb := st.Playback
	if pb == nil {
		return playerView{Offline: true}
	}
	if pb.Source == "" {
		return playerView{Empty: true}
	}
	v := playerView{
		Title:   pb.Title,
		Details: join(pb.Artist, pb.Album),
		Playing: pb.State == "play",
		Stopped: pb.State == "stop",
		Skip:    pb.Length > 1,
	}
	if cover := api.PlaybackCoverURL(st); cover != nil {
		v.Cover = *cover
	}
	switch pb.Source {
	case mpdplayer.SourceDisc:
		v.Source, v.Icon = "Audio CD", "disc"
		// An unknown disc has no titles
		if v.Title == "" {
			v.Position = pb.Position
		}
	case mpdplayer.SourceMount:
		v.Source, v.Icon, v.Mount = "USB", "usb", pb.Mount
		v.Title = cmp.Or(v.Title, path.Base(pb.File))
	case mpdplayer.SourceStream:
		v.Source, v.Icon = "Webradio", "radio"
		// The station is the title, what it plays comes and goes under it
		v.Title = cmp.Or(webradioName(st.PlayingWebradio()), pb.Name, streamHost(pb.URL))
		v.Details = join(pb.Artist, pb.Title)
		v.Live = !v.Stopped
		if v.Live {
			v.Webradio = webradios.Webradio{URL: pb.URL}.ID()
		}
	default:
		v.Source, v.Icon = "Library", "music"
		v.Title = cmp.Or(v.Title, path.Base(pb.File))
	}
	if !v.Live && !v.Stopped {
		v.Progress = newProgressView(*pb, now)
	}
	return v
}

// newProgressView is nil when MPD does not tell the time played.
func newProgressView(pb mpdplayer.Playback, now time.Time) *progressView {
	if pb.Elapsed == nil {
		return nil
	}
	p := &progressView{
		Position: pb.Position,
		Length:   pb.Length,
		Elapsed:  *pb.Elapsed,
		Starting: pb.Starting(),
	}
	if pb.Duration != nil {
		p.Duration = *pb.Duration
	}
	p.Ticking = pb.State == "play" && !p.Starting
	if p.Ticking {
		p.Elapsed += now.Sub(pb.At).Seconds()
	}
	if p.Duration > 0 {
		p.Elapsed = min(p.Elapsed, p.Duration)
	}
	return p
}

// webradioName is the name of w, "" without one. The name the stream sends may
// differ.
func webradioName(w *webradios.Webradio) string {
	if w == nil {
		return ""
	}
	return w.Name
}

// streamHost is the host of a stream, or its whole URL when it has none.
func streamHost(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	return u.Host
}

// discView is the disc in the drive.
type discView struct {
	Present   bool
	Resolving bool
	Title     string // "" for an unknown disc
	Artist    string
	Date      string
	Tracks    int
	Device    string
	Cover     string // URL, "" without one
	Playing   string // see playingState
}

func newDiscView(st state.State) discView {
	disc := st.Disc
	if disc == nil {
		return discView{}
	}
	v := discView{
		Present:   true,
		Resolving: disc.Status == state.Resolving,
		Title:     disc.Album,
		Artist:    disc.Artist,
		Date:      disc.Date,
		Tracks:    len(disc.Tracks),
		Device:    disc.Device,
		Playing:   playingState(st.Playback, mpdplayer.SourceDisc, ""),
	}
	if cover := api.DiscCoverURL(disc); cover != nil {
		v.Cover = *cover
	}
	return v
}

// mountsView is the USB storages mounted in MPD, unknown while it cannot be
// reached.
type mountsView struct {
	Offline bool
	Mounts  []mountView
}

type mountView struct {
	Name    string
	Storage string
	Path    string // of its routes in the web API
	Playing string // see playingState
}

func newMountsView(st state.State) mountsView {
	if st.Playback == nil {
		return mountsView{Offline: true}
	}
	var v mountsView
	for _, m := range st.Mounts {
		v.Mounts = append(v.Mounts, mountView{
			Name:    m.Name,
			Storage: m.Storage,
			Path:    "player/mounts/" + url.PathEscape(m.Name),
			Playing: playingState(st.Playback, mpdplayer.SourceMount, m.Name),
		})
	}
	return v
}

// playingState is the state of MPD, "play" or "pause", for the medium the
// current song comes from; "" for another one or once stopped.
func playingState(pb *mpdplayer.Playback, source, mount string) string {
	if pb == nil || pb.Source != source || pb.Mount != mount || pb.State == "stop" {
		return ""
	}
	return pb.State
}

// webradiosView is the webradios saved, unavailable when the playlist folder of
// MPD is unknown.
type webradiosView struct {
	Available bool
	Webradios []webradioView
}

type webradioView struct {
	ID      string
	Name    string
	URL     string
	Image   string // URL of its logo, "" without one
	Details string // country, codec, bitrate and genres
	Playing string // see playingState
}

func newWebradiosView(st state.State) webradiosView {
	if st.Webradios == nil {
		return webradiosView{}
	}
	v := webradiosView{Available: true}
	for _, w := range st.Webradios {
		v.Webradios = append(v.Webradios, newWebradioView(w, st.Playback))
	}
	return v
}

func newWebradioView(w webradios.Webradio, pb *mpdplayer.Playback) webradioView {
	quality := w.Codec
	if w.Bitrate > 0 {
		quality = strings.TrimSpace(fmt.Sprintf("%s %d", w.Codec, w.Bitrate))
	}
	v := webradioView{
		ID:   w.ID(),
		Name: cmp.Or(w.Name, streamHost(w.URL)),
		URL:  w.URL,
		// The genres last: a long list of them is cut
		Details: join(w.Country, quality, w.Genre),
	}
	if webradios.IsWebURL(w.Image) {
		v.Image = w.Image
	}
	if pb != nil && pb.URL == w.URL {
		v.Playing = playingState(pb, mpdplayer.SourceStream, "")
	}
	return v
}

// join joins the parts that are not empty.
func join(parts ...string) string {
	var known []string
	for _, p := range parts {
		if p != "" {
			known = append(known, p)
		}
	}
	return strings.Join(known, " · ")
}
