package api

import (
	"encoding/json"
	"fmt"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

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

// patchWebradio returns the change of a webradio by the JSON object patch.
// Decoding over the webradio keeps the fields left out or null. The result is
// validated as a whole, the fields kept included.
func patchWebradio(patch json.RawMessage) func(webradios.Webradio) (webradios.Webradio, error) {
	return func(w webradios.Webradio) (webradios.Webradio, error) {
		if err := json.Unmarshal(patch, &w); err != nil {
			return w, fmt.Errorf("%w: invalid JSON payload", webradios.ErrInvalid)
		}
		err := w.Validate()
		return w, err
	}
}

func newWebradioResponse(w webradios.Webradio) webradioResponse {
	return webradioResponse{
		ID: w.ID(), Name: nonZero(w.Name), URL: w.URL, Genre: nonZero(w.Genre), Image: nonZero(w.Image),
		Homepage: nonZero(w.Homepage), Country: nonZero(w.Country), Region: nonZero(w.Region),
		Language: nonZero(w.Language), Description: nonZero(w.Description), Codec: nonZero(w.Codec),
		Bitrate: nonZero(w.Bitrate), RadioBrowserUUID: nonZero(w.RadioBrowserUUID),
	}
}

// newWebradiosResponse lists the webradios, as an empty list rather than null
// when there is none.
func newWebradiosResponse(list []webradios.Webradio) []webradioResponse {
	res := make([]webradioResponse, 0, len(list))
	for _, w := range list {
		res = append(res, newWebradioResponse(w))
	}
	return res
}
