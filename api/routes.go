package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

type mountResponse struct {
	Name    string `json:"name"`
	Storage string `json:"storage"`
}

type statusResponse struct {
	Playback playbackResponse `json:"playback"`
	Disc     *discResponse    `json:"disc"`
	Mounts   []mountResponse  `json:"mounts"`
}

// atLayout is RFC 3339 with milliseconds, precise enough to move elapsed on.
const atLayout = "2006-01-02T15:04:05.000Z07:00"

// playbackResponse is the playback state, null standing for what is missing.
// At is when it was read: while playing, a client moves elapsed on by the
// time since.
type playbackResponse struct {
	At       string   `json:"at"`
	State    string   `json:"state"`
	Source   *string  `json:"source"`
	Mount    *string  `json:"mount"`
	Title    *string  `json:"title"`
	Artist   *string  `json:"artist"`
	Album    *string  `json:"album"`
	Name     *string  `json:"name"`
	URL      *string  `json:"url"`
	Position *int     `json:"position"`
	Length   int      `json:"length"`
	Elapsed  *float64 `json:"elapsed"`
	Duration *float64 `json:"duration"`
}

// discResponse is the disc in the drive, null standing for what is not known:
// everything but the device while it is resolving, the metadata of a disc
// unknown to the metadata sources.
type discResponse struct {
	ID     *string  `json:"id"`
	Device string   `json:"device"`
	Status string   `json:"status"`
	Album  *string  `json:"album"`
	Artist *string  `json:"artist"`
	Date   *string  `json:"date"`
	Genre  *string  `json:"genre"`
	Tracks []string `json:"tracks"`
}

// errNoPlayback is the status or the mounts asked while MPD cannot be
// reached: the state does not know them.
var errNoPlayback = fmt.Errorf("%w: no connection to MPD", mpdplayer.ErrMPD)

func (s *Server) registerPlayerRoutes(p Player) {
	s.mux.HandleFunc(
		"GET /player/status",
		func(w http.ResponseWriter, r *http.Request) {
			st := p.State()
			if st.Playback == nil {
				writeError(w, errNoPlayback)
				return
			}
			writeJSON(w, newStatusResponse(st))
		},
	)
	s.mux.HandleFunc(
		"POST /player/stop",
		withAction(p.Stop),
	)

	s.mux.HandleFunc(
		"POST /player/disc/play",
		withDisc(p.PlayDisc),
	)
	s.mux.HandleFunc(
		"POST /player/disc/stop",
		withAction(p.StopDisc),
	)
	s.mux.HandleFunc(
		"POST /player/disc/clear",
		withAction(p.ClearDisc),
	)
	s.mux.HandleFunc(
		"POST /player/disc/eject",
		withDisc(p.EjectDisc),
	)

	s.mux.HandleFunc(
		"GET /player/mounts",
		func(w http.ResponseWriter, r *http.Request) {
			st := p.State()
			if st.Playback == nil {
				writeError(w, errNoPlayback)
				return
			}
			writeJSON(w, newMountsResponse(st.Mounts))
		},
	)
	s.mux.HandleFunc(
		"POST /player/mounts/{name}/play",
		withMount(p.PlayMount),
	)
	s.mux.HandleFunc(
		"POST /player/mounts/{name}/stop",
		withMount(p.StopMount),
	)
	s.mux.HandleFunc(
		"POST /player/mounts/{name}/clear",
		withMount(p.ClearMount),
	)
	s.mux.HandleFunc(
		"POST /player/mounts/{name}/eject",
		withMount(p.EjectMount),
	)

	s.mux.HandleFunc(
		"POST /player/stream/play",
		withBody(validateStream, func(w http.ResponseWriter, r *http.Request, req *streamRequest) {
			handleActionError(w, p.PlayURL(req.URL))
		}),
	)
}

// handleActionError writes the HTTP response of a player action.
func handleActionError(w http.ResponseWriter, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// writeError writes err as plain text, with the HTTP status telling what
// failed: 502 for MPD, 404 for an unknown mount, 409 for the disc drives.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mpdplayer.ErrMPD):
		http.Error(w, err.Error(), http.StatusBadGateway)
	case errors.Is(err, mpdplayer.ErrUnknownMount):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, detect.ErrNoDisc), errors.Is(err, detect.ErrSeveralDiscs),
		errors.Is(err, detect.ErrNoDrive), errors.Is(err, detect.ErrSeveralDrives):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// withDisc wraps a disc action on the drive holding the disc.
func withDisc(fn func(drive string) error) http.HandlerFunc {
	return withAction(func() error { return fn("") })
}

// withAction wraps a no-arg player action into an http.HandlerFunc.
func withAction(fn func() error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleActionError(w, fn())
	}
}

// newMountsResponse lists the mounts, as an empty list rather than null when
// there is none.
func newMountsResponse(mounts []mpdplayer.Mount) []mountResponse {
	res := make([]mountResponse, 0, len(mounts))
	for _, m := range mounts {
		res = append(res, mountResponse{Name: m.Name, Storage: m.Storage})
	}
	return res
}

// withMount wraps a player action on the mount named in the path.
func withMount(fn func(name string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleActionError(w, fn(r.PathValue("name")))
	}
}

// newStatusResponse is the status object, from a state holding the playback.
func newStatusResponse(st state.State) statusResponse {
	return statusResponse{
		Playback: newPlaybackResponse(*st.Playback),
		Disc:     newDiscResponse(st.Disc),
		Mounts:   newMountsResponse(st.Mounts),
	}
}

func newPlaybackResponse(pb mpdplayer.Playback) playbackResponse {
	return playbackResponse{
		At:       pb.At.UTC().Format(atLayout),
		State:    pb.State,
		Source:   nonZero(pb.Source),
		Mount:    nonZero(pb.Mount),
		Title:    nonZero(pb.Title),
		Artist:   nonZero(pb.Artist),
		Album:    nonZero(pb.Album),
		Name:     nonZero(pb.Name),
		URL:      nonZero(pb.URL),
		Position: nonZero(pb.Position),
		Length:   pb.Length,
		Elapsed:  pb.Elapsed,
		Duration: pb.Duration,
	}
}

func newDiscResponse(disc *state.Disc) *discResponse {
	if disc == nil {
		return nil
	}
	return &discResponse{
		ID:     nonZero(disc.ID),
		Device: disc.Device,
		Status: string(disc.Status),
		Album:  nonZero(disc.Album),
		Artist: nonZero(disc.Artist),
		Date:   nonZero(disc.Date),
		Genre:  nonZero(disc.Genre),
		Tracks: disc.Tracks,
	}
}

// nonZero points to v, nil when v is the zero value.
func nonZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}
