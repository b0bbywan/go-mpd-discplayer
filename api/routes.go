package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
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
	Cover    *string  `json:"cover"`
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
	Cover  *string  `json:"cover"`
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
		"GET /player/cover",
		func(w http.ResponseWriter, r *http.Request) {
			st := p.State()
			if st.Playback == nil {
				writeError(w, errNoPlayback)
				return
			}
			version := songCoverVersion(*st.Playback)
			v := r.URL.Query().Get("v")
			if version == "" || (v != "" && v != version) {
				http.NotFound(w, r)
				return
			}
			cover, err := p.SongCover(st.Playback.File)
			if errors.Is(err, mpdplayer.ErrNoCover) {
				noSongCover(w, r)
				return
			}
			if err != nil {
				writeError(w, err)
				return
			}
			serveSongCover(w, r, cover)
		},
	)
	s.mux.HandleFunc(
		"GET /discs/{id}/cover",
		func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if !discIDPattern.MatchString(id) {
				http.NotFound(w, r)
				return
			}
			path, err := p.DiscCover(id)
			if err != nil {
				handleFileError(w, r, err)
				return
			}
			serveCover(w, r, path)
		},
	)
	s.mux.HandleFunc(
		"POST /player/play",
		withAction(p.Play),
	)
	s.mux.HandleFunc(
		"POST /player/pause",
		withAction(p.Pause),
	)
	s.mux.HandleFunc(
		"POST /player/next",
		withAction(p.Next),
	)
	s.mux.HandleFunc(
		"POST /player/previous",
		withAction(p.Previous),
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
		"GET /player/webradios",
		func(w http.ResponseWriter, r *http.Request) {
			list := p.State().Webradios
			if list == nil {
				writeError(w, webradios.ErrNoFolder)
				return
			}
			writeJSON(w, newWebradiosResponse(list))
		},
	)
	s.mux.HandleFunc(
		"POST /player/webradios",
		withBody((*webradios.Webradio).Validate, func(w http.ResponseWriter, r *http.Request, req *webradios.Webradio) {
			saved, err := p.AddWebradio(*req)
			writeWebradio(w, saved, err, http.StatusCreated)
		}),
	)
	s.mux.HandleFunc(
		"PUT /player/webradios/{id}",
		withBody((*webradios.Webradio).Validate, func(w http.ResponseWriter, r *http.Request, req *webradios.Webradio) {
			saved, err := p.UpdateWebradio(r.PathValue("id"), *req)
			writeWebradio(w, saved, err, http.StatusOK)
		}),
	)
	s.mux.HandleFunc(
		"PATCH /player/webradios/{id}",
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *json.RawMessage) {
			saved, err := p.PatchWebradio(r.PathValue("id"), patchWebradio(*req))
			writeWebradio(w, saved, err, http.StatusOK)
		}),
	)
	s.mux.HandleFunc(
		"DELETE /player/webradios/{id}",
		func(w http.ResponseWriter, r *http.Request) {
			if err := p.RemoveWebradio(r.PathValue("id")); err != nil {
				writeError(w, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		},
	)
	s.mux.HandleFunc(
		"POST /player/webradios/{id}/play",
		func(w http.ResponseWriter, r *http.Request) {
			handleActionError(w, p.PlayWebradio(r.PathValue("id")))
		},
	)

	s.mux.HandleFunc(
		"POST /player/stream/play",
		withBody(validateStream, func(w http.ResponseWriter, r *http.Request, req *webradios.Webradio) {
			handleActionError(w, p.PlayStream(*req))
		}),
	)
}

// discIDPattern matches a FreeDB disc id, the name of a disc in the cache.
var discIDPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)

// serveCover serves the cover file at path. Asked with the version the
// status gives, it is cached forever, its URL changing with the cover;
// otherwise the client checks it is still the same each time.
func serveCover(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		handleFileError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		handleFileError(w, r, err)
		return
	}
	if r.URL.Query().Has("v") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}

// serveSongCover serves cover, read from the current song. Asked with the
// version the status gives, it is cached for a day only: replacing the image of
// the folder does not change its URL. The file comes from the user, so anything
// but an image is left out.
func serveSongCover(w http.ResponseWriter, r *http.Request, cover []byte) {
	contentType := http.DetectContentType(cover)
	if !strings.HasPrefix(contentType, "image/") {
		noSongCover(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Has("v") {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(cover))
}

// noSongCover answers 404 for a current song without cover. Asked with the
// version the status gives, the answer is cached for about the time of a song:
// the UI asks again each time it renders the song.
func noSongCover(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("v") {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	http.Error(w, mpdplayer.ErrNoCover.Error(), http.StatusNotFound)
}

// handleFileError answers 404 for a missing file, 500 otherwise.
func handleFileError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// handleActionError writes the HTTP response of a player action.
func handleActionError(w http.ResponseWriter, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// writeWebradio writes the webradio saved, with status, or the error.
func writeWebradio(w http.ResponseWriter, saved webradios.Webradio, err error, status int) {
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, newWebradioResponse(saved))
}

// writeError writes err as plain text, with the HTTP status telling what
// failed: 502 for MPD or a webradio directory, 404 for something unknown, a song
// without cover or the webradios without their folder, 409 for the disc drives
// or a webradio saved already, 400 for an invalid webradio or search.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, mpdplayer.ErrMPD), errors.Is(err, webradios.ErrUnavailable):
		http.Error(w, err.Error(), http.StatusBadGateway)
	case errors.Is(err, mpdplayer.ErrUnknownMount), errors.Is(err, mpdplayer.ErrNoCover),
		errors.Is(err, webradios.ErrUnknown), errors.Is(err, webradios.ErrNoFolder),
		errors.Is(err, webradios.ErrUnknownDirectory), errors.Is(err, webradios.ErrUnknownFilter):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, webradios.ErrInvalid), errors.Is(err, errInvalidSearch):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, webradios.ErrExists):
		http.Error(w, err.Error(), http.StatusConflict)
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
		Playback: newPlaybackResponse(st),
		Disc:     newDiscResponse(st.Disc),
		Mounts:   newMountsResponse(st.Mounts),
	}
}

// newPlaybackResponse is the playback of a state holding one.
func newPlaybackResponse(st state.State) playbackResponse {
	pb := *st.Playback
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
		Cover:    PlaybackCoverURL(st),
	}
}

// PlaybackCoverURL is the URL of the cover of the current song of st, nil
// without one. It is relative to the API root like DiscCoverURL: the cover of
// the disc for a disc, which MPD does not know. A stream has the logo of its
// webradio, an absolute URL. MPD is not asked whether a song has a cover, so the
// URL may answer 404.
func PlaybackCoverURL(st state.State) *string {
	if st.Playback == nil {
		return nil
	}
	pb := *st.Playback
	switch pb.Source {
	case mpdplayer.SourceDisc:
		if st.Disc == nil {
			return nil
		}
		return DiscCoverURL(st.Disc)
	case mpdplayer.SourceStream:
		return webradioLogo(st.Webradios, pb.URL)
	}
	version := songCoverVersion(pb)
	if version == "" {
		return nil
	}
	url := "player/cover?v=" + version
	return &url
}

// webradioLogo is the URL of the logo of the webradio of the stream url, nil
// without one. Another client may have written anything in the playlist, so
// only an http or https URL is kept.
func webradioLogo(list []webradios.Webradio, url string) *string {
	for _, w := range list {
		if w.URL == url && webradios.IsWebURL(w.Image) {
			return &w.Image
		}
	}
	return nil
}

// songCoverVersion identifies the cover of the current song, "" when it is not
// a file of the library or of a USB storage. The modification time tells apart
// two storages with the same name and paths.
func songCoverVersion(pb mpdplayer.Playback) string {
	if pb.Source != mpdplayer.SourceMount && pb.Source != mpdplayer.SourceLibrary {
		return ""
	}
	h := fnv.New64a()
	_, _ = io.WriteString(h, pb.File+"\x00"+pb.Modified)
	return fmt.Sprintf("%016x", h.Sum64())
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
		Cover:  DiscCoverURL(disc),
	}
}

// DiscCoverURL is the URL of the disc cover, nil without one. It is relative to
// the API root, so it resolves behind a proxy prefix too. Its version changes
// with the cover, so it can be cached forever.
func DiscCoverURL(disc *state.Disc) *string {
	if disc.ID == "" || disc.CoverModTime.IsZero() {
		return nil
	}
	url := fmt.Sprintf("discs/%s/cover?v=%d", disc.ID, disc.CoverModTime.UnixMilli())
	return &url
}

// nonZero points to v, nil when v is the zero value.
func nonZero[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}
