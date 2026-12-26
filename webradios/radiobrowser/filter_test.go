package radiobrowser

import (
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestFilterValues(t *testing.T) {
	tests := []struct {
		filter webradios.Filter
		query  webradios.FilterQuery
		answer string
		path   string
		want   []webradios.FilterValue
		more   bool
	}{
		{
			webradios.FilterCountries, webradios.FilterQuery{Name: "not applied", Limit: 300},
			`[{"name":"France","iso_3166_1":"FR","stationcount":3207},{"name":"","iso_3166_1":"UN","stationcount":2},{"name":"Nowhere","iso_3166_1":"","stationcount":1}]`,
			"/json/countries/", []webradios.FilterValue{{Value: "FR", Name: "France", Webradios: 3207}}, false,
		},
		{
			webradios.FilterLanguages, webradios.FilterQuery{Name: "Fre", Limit: 1, Offset: 2},
			`[{"name":"french","iso_639":"fr","stationcount":3372},{"name":"frenc","iso_639":null,"stationcount":1}]`,
			"/json/languages/fre", []webradios.FilterValue{{Value: "french", Name: "french", Webradios: 3372}}, true,
		},
		{
			webradios.FilterGenres, webradios.FilterQuery{Name: "r&b/soul?", Limit: 1},
			`[]`, "/json/tags/r&b%2Fsoul%3F", nil, false,
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.filter), func(t *testing.T) {
			server, requests := newTestServer(t, answer(tt.answer))
			c, _ := newTestClient(server)
			values, more, err := c.FilterValues(t.Context(), tt.filter, tt.query)
			if err != nil || more != tt.more || !reflect.DeepEqual(values, tt.want) {
				t.Errorf("FilterValues() = %+v, %v, %v, want %+v, %v", values, more, err, tt.want, tt.more)
			}
			got := requests()
			if len(got) != 1 {
				t.Fatalf("%d requests, want 1", len(got))
			}
			params := pageParams(tt.query.Limit, tt.query.Offset)
			params["order"], params["reverse"] = []string{"stationcount"}, []string{"true"}
			if got[0].URL.EscapedPath() != tt.path || !reflect.DeepEqual(got[0].URL.Query(), url.Values(params)) {
				t.Errorf("request = %s, want %s?%s", got[0].URL, tt.path, params.Encode())
			}
		})
	}
}

func TestFilterValuesUnknown(t *testing.T) {
	c, lookups := newTestClient()
	if _, _, err := c.FilterValues(t.Context(), "codecs", webradios.FilterQuery{Limit: 1}); !errors.Is(err, webradios.ErrUnknownFilter) || lookups() != 0 {
		t.Errorf("FilterValues() error = %v, %d lookups, want ErrUnknownFilter without any", err, lookups())
	}
}
