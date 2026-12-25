package webradios

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestID(t *testing.T) {
	a, b := Webradio{URL: "https://a.example/", Name: "A"}, Webradio{URL: "https://b.example/", Name: "A"}
	if a.ID() == b.ID() || a.ID() != (Webradio{URL: a.URL}).ID() || len(a.ID()) != 16 {
		t.Errorf("ids %q and %q, want one per URL, whatever the name", a.ID(), b.ID())
	}
}

// The web API tests what is refused.
func TestValidateTrims(t *testing.T) {
	w := Webradio{URL: " https://a.example/\n", Name: "\tA ", Genre: " Jazz"}
	want := Webradio{URL: "https://a.example/", Name: "A", Genre: "Jazz"}
	if err := w.Validate(); err != nil || !reflect.DeepEqual(w, want) {
		t.Errorf("Validate() = %v, %+v, want %+v", err, w, want)
	}
}

func TestChanges(t *testing.T) {
	a := Webradio{URL: "https://a.example/", Name: "A", other: []string{"#PLAYLIST:A"}}
	b := Webradio{URL: "https://b.example/", Name: "B"}
	list := []Webradio{a, b}
	snapshot := slices.Clone(list)

	if _, err := Add(list, Webradio{URL: a.URL, Name: "Again"}); !errors.Is(err, ErrExists) {
		t.Errorf("Add() of a URL saved: error = %v, want ErrExists", err)
	}
	c := Webradio{URL: "https://c.example/", Name: "C"}
	if got, err := Add(list, c); err != nil || !reflect.DeepEqual(got, []Webradio{a, b, c}) {
		t.Errorf("Add() = %v, %v", got, err)
	}

	// A new URL, its place and the lines of other clients kept
	renamed := Webradio{URL: "https://a2.example/", Name: "A2"}
	got, err := Update(list, a.ID(), renamed)
	renamed.other = a.other
	if err != nil || !reflect.DeepEqual(got, []Webradio{renamed, b}) {
		t.Errorf("Update() = %v, %v", got, err)
	}
	if _, err := Update(list, a.ID(), Webradio{URL: b.URL}); !errors.Is(err, ErrExists) {
		t.Errorf("Update() to the URL of another: error = %v, want ErrExists", err)
	}
	if _, err := Update(list, a.ID(), Webradio{URL: a.URL, Name: "Same URL"}); err != nil {
		t.Errorf("Update() keeping its URL: error = %v", err)
	}

	if got, err := Remove(list, a.ID()); err != nil || !reflect.DeepEqual(got, []Webradio{b}) {
		t.Errorf("Remove() = %v, %v", got, err)
	}
	for name, err := range map[string]error{
		"update": func() error { _, err := Update(list, "nope", b); return err }(),
		"remove": func() error { _, err := Remove(list, "nope"); return err }(),
	} {
		if !errors.Is(err, ErrUnknown) {
			t.Errorf("%s of an unknown id: error = %v, want ErrUnknown", name, err)
		}
	}
	// The state is never changed in place
	if !reflect.DeepEqual(list, snapshot) {
		t.Errorf("list changed to %v", list)
	}
}
