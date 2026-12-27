package webradios

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

var (
	zed    = Webradio{URL: "https://z.example/", Name: "Zed Jazz", Genre: "Jazz, Soul", Country: "France", Language: "french", Codec: "MP3", Bitrate: 128}
	alpha  = Webradio{URL: "https://a.example/", Name: "Alpha", Genre: "jazz", Country: "The United States Of America", Language: "english", Codec: "AAC", Bitrate: 320}
	byHand = Webradio{URL: "https://b.example/", Name: "By hand"}
)

func countryName(code string) (string, error) {
	return map[string]string{"FR": "France", "US": "The United States Of America"}[code], nil
}

func TestMatch(t *testing.T) {
	list := []Webradio{zed, alpha, byHand}
	for _, tt := range []struct {
		name string
		q    Query
		want []Webradio
	}{
		{"no filter", Query{}, list},
		{"name", Query{Name: "ALPHA"}, []Webradio{alpha}},
		{"genre", Query{Genre: "jazz"}, []Webradio{zed, alpha}},
		{"language", Query{Language: "french"}, []Webradio{zed}},
		{"codec", Query{Codec: "mp3"}, []Webradio{zed}},
		{"bitrate", Query{BitrateMin: 200}, []Webradio{alpha}},
		{"country", Query{CountryCode: "US"}, []Webradio{alpha}},
		{"unknown country", Query{CountryCode: "XX"}, nil},
		{"several filters", Query{CountryCode: "FR", Genre: "jazz"}, []Webradio{zed}},
		{"by popularity", Query{Order: OrderPopularity}, list},
		{"by name", Query{Order: OrderName}, []Webradio{alpha, byHand, zed}},
		{"by bitrate", Query{Order: OrderBitrate}, []Webradio{alpha, zed, byHand}},
		{"next page", Query{Limit: 1, Offset: 1}, list},
	} {
		got, err := tt.q.Match(list, countryName)
		if err != nil || len(got) != len(tt.want) || len(got) > 0 && !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: Match() = %+v, %v, want %+v", tt.name, got, err, tt.want)
		}
	}
	if want := []Webradio{zed, alpha, byHand}; !reflect.DeepEqual(list, want) {
		t.Errorf("the list was changed: %+v", list)
	}
}

// A filter added to Query has to be added to Match too.
func TestMatchAppliesEachFilter(t *testing.T) {
	notFilters := []string{"Order", "Limit", "Offset"}
	for field := range reflect.TypeFor[Query]().Fields() {
		if slices.Contains(notFilters, field.Name) {
			continue
		}
		var q Query
		switch v := reflect.ValueOf(&q).Elem().FieldByIndex(field.Index); v.Kind() {
		case reflect.String:
			v.SetString("matching nothing")
		case reflect.Int:
			v.SetInt(1 << 30)
		default:
			t.Fatalf("%s: a kind of filter to add to this test", field.Name)
		}
		if got, err := q.Match([]Webradio{zed, alpha, byHand}, countryName); err != nil || len(got) > 0 {
			t.Errorf("%s is not applied: Match() = %+v, %v", field.Name, got, err)
		}
	}
}

func TestMatchCountryName(t *testing.T) {
	errFake := errors.New("unavailable")
	calls := 0
	failing := func(string) (string, error) { calls++; return "", errFake }
	if got, err := (Query{Name: "nope", CountryCode: "FR"}).Match([]Webradio{zed}, failing); err != nil || len(got) > 0 || calls != 0 {
		t.Errorf("Match() = %+v, %v, %d calls without a webradio to check", got, err, calls)
	}
	if got, err := (Query{CountryCode: "FR"}).Match([]Webradio{zed}, failing); !errors.Is(err, errFake) || got != nil {
		t.Errorf("Match() = %+v, %v, want the error of countryName", got, err)
	}
}
