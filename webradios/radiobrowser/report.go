package radiobrowser

import (
	"context"
	"io"
	"regexp"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// ReportPlay counts a click on w, which the stations are ranked by. The servers
// count one a day for an IP address and a station.
func (c *Client) ReportPlay(ctx context.Context, w webradios.Webradio) error {
	if !uuidPattern.MatchString(w.RadioBrowserUUID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return c.get(ctx, "/json/url/"+w.RadioBrowserUUID, nil, func(r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	})
}
