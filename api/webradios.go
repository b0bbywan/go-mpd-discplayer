package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// errInvalidWebradio is returned for a webradio that cannot be saved.
var errInvalidWebradio = errors.New("invalid webradio")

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

// validateWebradio trims the fields of w and checks them. Each is written on a
// line of the playlist, so none may hold a line break.
func validateWebradio(w *state.Webradio) error {
	for _, v := range reflect.ValueOf(w).Elem().Fields() {
		if v.Kind() != reflect.String {
			continue
		}
		v.SetString(strings.TrimSpace(v.String()))
		if strings.ContainsFunc(v.String(), unicode.IsControl) {
			return fmt.Errorf("%w: fields must not hold control characters", errInvalidWebradio)
		}
	}
	switch {
	case w.Name == "":
		return fmt.Errorf("%w: name is required", errInvalidWebradio)
	case !isWebURL(w.URL):
		return fmt.Errorf("%w: url must be an http or https URL", errInvalidWebradio)
	case w.Image != "" && !isWebURL(w.Image):
		return fmt.Errorf("%w: image must be an http or https URL", errInvalidWebradio)
	case w.Homepage != "" && !isWebURL(w.Homepage):
		return fmt.Errorf("%w: homepage must be an http or https URL", errInvalidWebradio)
	case w.Bitrate < 0:
		return fmt.Errorf("%w: bitrate must not be negative", errInvalidWebradio)
	}
	return nil
}

// patchWebradio returns the change of a webradio by the JSON object patch.
// Decoding over the webradio keeps the fields left out or null. The result is
// validated as a whole, the fields kept included.
func patchWebradio(patch json.RawMessage) func(state.Webradio) (state.Webradio, error) {
	return func(w state.Webradio) (state.Webradio, error) {
		if err := json.Unmarshal(patch, &w); err != nil {
			return w, fmt.Errorf("%w: invalid JSON payload", errInvalidWebradio)
		}
		return w, validateWebradio(&w)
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
