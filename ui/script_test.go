package ui

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

var (
	// A selector is a string of its own, starting with an id, a class or an
	// attribute, but for the ones starting with an element.
	scriptSelector = regexp.MustCompile("['`]((?:button|summary)?[.#\\[][^'`]*)['`]")
	scriptID       = regexp.MustCompile(`getElementById\('([^']+)'\)`)
	scriptData     = regexp.MustCompile(`\.dataset\.(\w+)`)
	scriptDataVars = regexp.MustCompile(`const \{([^}]+)\} = [\w.]+\.dataset`)

	selectorID    = regexp.MustCompile(`#([\w-]+)`)
	selectorClass = regexp.MustCompile(`\.([a-z][\w-]*)`)
	selectorData  = regexp.MustCompile(`\[data-([\w-]+)`)
	quoted        = regexp.MustCompile(`"[^"]*"`)
)

// What ui.js looks for is in the templates: renamed in one of them only, it
// would break the page without an error.
func TestScriptFindsTemplates(t *testing.T) {
	content, err := staticFS.ReadFile("static/ui.js")
	if err != nil {
		t.Fatal(err)
	}
	script := string(content)
	// The ones ui.js sets itself
	own := []string{"class on", "data id", "data text"}

	wanted := map[string]bool{}
	want := func(kind string, matches [][]string) {
		for _, m := range matches {
			wanted[kind+" "+m[1]] = true
		}
	}
	want("id", scriptID.FindAllStringSubmatch(script, -1))
	want("data", scriptData.FindAllStringSubmatch(script, -1))
	for _, m := range scriptDataVars.FindAllStringSubmatch(script, -1) {
		for name := range strings.SplitSeq(m[1], ",") {
			wanted["data "+strings.TrimSpace(name)] = true
		}
	}
	for _, m := range scriptSelector.FindAllStringSubmatch(script, -1) {
		selector := quoted.ReplaceAllString(m[1], "")
		want("id", selectorID.FindAllStringSubmatch(selector, -1))
		want("class", selectorClass.FindAllStringSubmatch(selector, -1))
		want("data", selectorData.FindAllStringSubmatch(selector, -1))
	}
	if len(wanted) < 30 {
		t.Fatalf("only %d names found in ui.js: is it still read right?", len(wanted))
	}

	body := renderedAll(t)
	for name := range wanted {
		kind, value, _ := strings.Cut(name, " ")
		pattern := map[string]string{
			"id":    ` id="` + value + `"`,
			"class": ` class="([^"]* )?` + value + `[ "]`,
			"data":  ` data-` + value + `[ =>]`,
		}[kind]
		if !slices.Contains(own, name) && !regexp.MustCompile(pattern).MatchString(body) {
			t.Errorf("ui.js looks for the %s, that no template has", name)
		}
	}
}

// renderedAll is all that the templates render: the page with a song and with a
// webradio playing, the results of a search and the values of a filter.
func renderedAll(t *testing.T) string {
	t.Helper()
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP", Image: "https://radio.example/fip.png"}
	tuner := &fakeTuner{
		directories: []string{"radiobrowser"},
		found:       []webradios.Webradio{fip},
		values:      []webradios.FilterValue{{Value: "FR", Name: "France"}},
		more:        true,
	}
	tuner.SetWebradios([]webradios.Webradio{fip})
	tuner.SetPlayback(&mpdplayer.Playback{State: "play", Source: mpdplayer.SourceMount, Mount: "KEY", File: "KEY/a.flac", Length: 1, Elapsed: seconds(3), Duration: seconds(60)})
	body := getPath(t, tuner, "/").Body.String()
	tuner.SetPlayback(&mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream, URL: fip.URL, Length: 1})
	for _, path := range []string{"/", "/search/radiobrowser", "/search/radiobrowser/countries"} {
		body += getPath(t, tuner, path).Body.String()
	}
	return body
}

// Each order and each filter has an icon of its own: the templates give the ones
// they do not know the last icon.
func TestSearchIcons(t *testing.T) {
	check := func(template string, names []string) {
		icons := map[string]string{}
		for _, name := range names {
			var b bytes.Buffer
			if err := templates.ExecuteTemplate(&b, template, name); err != nil {
				t.Fatal(err)
			}
			if other, ok := icons[b.String()]; ok {
				t.Errorf("%s: %s has the icon of %s", template, name, other)
			}
			icons[b.String()] = name
		}
	}
	var orders, filters []string
	for _, o := range webradios.Orders {
		orders = append(orders, string(o))
	}
	for _, f := range searchFilters {
		filters = append(filters, string(f.Filter))
	}
	check("icon-order", orders)
	check("icon-filter", filters)
}
