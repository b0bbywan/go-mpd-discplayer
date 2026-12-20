package api

import (
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/b0bbywan/go-mpd-discplayer/state"
)

const maxRequestBodySize = 1 << 20 // 1 MB

type streamRequest struct {
	URL string `json:"url"`
}

// withBody parses and validates a JSON request body, then calls next.
func withBody[T any](
	validate func(*T) error,
	next func(w http.ResponseWriter, r *http.Request, req *T),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := r.Body.Close(); err != nil {
				log.Printf("[api] failed to close request body: %v", err)
			}
		}()

		if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)

		var req T
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "invalid JSON payload", http.StatusBadRequest)
			return
		}

		if validate != nil {
			if err := validate(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}

		next(w, r, &req)
	}
}

// writeJSON writes v as the JSON response body.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("[api] failed to write response: %v", err)
	}
}

// webradioRequest is a webradio to save. Its fields are the ones of
// webradioResponse but the id.
type webradioRequest struct {
	Name             string `json:"name"`
	URL              string `json:"url"`
	Genre            string `json:"genre"`
	Image            string `json:"image"`
	Homepage         string `json:"homepage"`
	Country          string `json:"country"`
	Region           string `json:"region"`
	Language         string `json:"language"`
	Description      string `json:"description"`
	Codec            string `json:"codec"`
	Bitrate          int    `json:"bitrate"`
	RadioBrowserUUID string `json:"radiobrowser_uuid"`
}

// webradioResponse is a saved webradio, null standing for what is not known.
// A webradio added by another client may have no name.
type webradioResponse struct {
	ID               string  `json:"id"`
	Name             *string `json:"name"`
	URL              string  `json:"url"`
	Genre            *string `json:"genre"`
	Image            *string `json:"image"`
	Homepage         *string `json:"homepage"`
	Country          *string `json:"country"`
	Region           *string `json:"region"`
	Language         *string `json:"language"`
	Description      *string `json:"description"`
	Codec            *string `json:"codec"`
	Bitrate          *int    `json:"bitrate"`
	RadioBrowserUUID *string `json:"radiobrowser_uuid"`
}

// isWebURL tells whether s is an http or https URL.
func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// validateStream accepts http and https URLs only: the route is meant for
// webradios, not for files on the player.
func validateStream(req *streamRequest) error {
	if !isWebURL(req.URL) {
		return errors.New("url must be an http or https URL")
	}
	return nil
}

// webradioPatch changes the fields of a saved webradio that it gives: one
// left out or null is kept, an empty one is cleared.
type webradioPatch struct {
	Name             *string `json:"name"`
	URL              *string `json:"url"`
	Genre            *string `json:"genre"`
	Image            *string `json:"image"`
	Homepage         *string `json:"homepage"`
	Country          *string `json:"country"`
	Region           *string `json:"region"`
	Language         *string `json:"language"`
	Description      *string `json:"description"`
	Codec            *string `json:"codec"`
	Bitrate          *int    `json:"bitrate"`
	RadioBrowserUUID *string `json:"radiobrowser_uuid"`
}

// validateWebradio trims the fields of req and checks them, as a patch
// giving them all.
func validateWebradio(req *webradioRequest) error {
	return validateWebradioPatch(req.patch())
}

// validateWebradioPatch trims the fields p gives and checks them. Each is
// written on a line of the playlist, so none may hold a line break.
func validateWebradioPatch(p *webradioPatch) error {
	for _, field := range []*string{
		p.Name, p.URL, p.Genre, p.Image, p.Homepage, p.Country,
		p.Region, p.Language, p.Description, p.Codec, p.RadioBrowserUUID,
	} {
		if field == nil {
			continue
		}
		*field = strings.TrimSpace(*field)
		if strings.ContainsFunc(*field, unicode.IsControl) {
			return errors.New("fields must not hold control characters")
		}
	}
	switch {
	case p.Name != nil && *p.Name == "":
		return errors.New("name is required")
	case p.URL != nil && !isWebURL(*p.URL):
		return errors.New("url must be an http or https URL")
	case p.Image != nil && *p.Image != "" && !isWebURL(*p.Image):
		return errors.New("image must be an http or https URL")
	case p.Homepage != nil && *p.Homepage != "" && !isWebURL(*p.Homepage):
		return errors.New("homepage must be an http or https URL")
	case p.Bitrate != nil && *p.Bitrate < 0:
		return errors.New("bitrate must not be negative")
	}
	return nil
}

// patch is the patch giving every field of req. Its fields point to the ones
// of req.
func (req *webradioRequest) patch() *webradioPatch {
	return &webradioPatch{
		Name: &req.Name, URL: &req.URL, Genre: &req.Genre, Image: &req.Image, Homepage: &req.Homepage,
		Country: &req.Country, Region: &req.Region, Language: &req.Language, Description: &req.Description,
		Codec: &req.Codec, Bitrate: &req.Bitrate, RadioBrowserUUID: &req.RadioBrowserUUID,
	}
}

func (p *webradioPatch) apply(w state.Webradio) state.Webradio {
	for _, f := range []struct {
		from *string
		to   *string
	}{
		{p.Name, &w.Name}, {p.URL, &w.URL}, {p.Genre, &w.Genre}, {p.Image, &w.Image},
		{p.Homepage, &w.Homepage}, {p.Country, &w.Country}, {p.Region, &w.Region},
		{p.Language, &w.Language}, {p.Description, &w.Description}, {p.Codec, &w.Codec},
		{p.RadioBrowserUUID, &w.RadioBrowserUUID},
	} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if p.Bitrate != nil {
		w.Bitrate = *p.Bitrate
	}
	return w
}

func (req *webradioRequest) webradio() state.Webradio {
	return state.Webradio{
		Name: req.Name, URL: req.URL, Genre: req.Genre, Image: req.Image, Homepage: req.Homepage,
		Country: req.Country, Region: req.Region, Language: req.Language, Description: req.Description,
		Codec: req.Codec, Bitrate: req.Bitrate, RadioBrowserUUID: req.RadioBrowserUUID,
	}
}

func newWebradioResponse(w state.Webradio) webradioResponse {
	return webradioResponse{
		ID: w.ID(), Name: nonZero(w.Name), URL: w.URL, Genre: nonZero(w.Genre), Image: nonZero(w.Image),
		Homepage: nonZero(w.Homepage), Country: nonZero(w.Country), Region: nonZero(w.Region),
		Language: nonZero(w.Language), Description: nonZero(w.Description), Codec: nonZero(w.Codec),
		Bitrate: nonZero(w.Bitrate), RadioBrowserUUID: nonZero(w.RadioBrowserUUID),
	}
}

// newWebradiosResponse lists the webradios, as an empty list rather than null
// when there is none.
func newWebradiosResponse(list []state.Webradio) []webradioResponse {
	res := make([]webradioResponse, 0, len(list))
	for _, w := range list {
		res = append(res, newWebradioResponse(w))
	}
	return res
}
