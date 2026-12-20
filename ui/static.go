package ui

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"path"
	"strings"
)

//go:embed templates/*.gohtml
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

var templates = template.Must(template.ParseFS(templatesFS, "templates/*.gohtml"))

// etags are the ETags of the static files, by name: embedded, they have no
// modification time.
var etags = staticETags()

func staticETags() map[string]string {
	entries, err := staticFS.ReadDir("static")
	if err != nil {
		panic(err) // embedded, it cannot be missing
	}
	tags := make(map[string]string, len(entries))
	for _, e := range entries {
		content, err := staticFS.ReadFile("static/" + e.Name())
		if err != nil {
			panic(err)
		}
		tags[e.Name()] = fmt.Sprintf(`"%x"`, sha256.Sum256(content))
	}
	return tags
}

// serveStatic serves a static file, which the client checks is still the same
// each time.
func serveStatic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	etag, ok := etags[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, staticFS, "static/"+name)
}

// basePath is the path the page is served under, for its <base>: the
// X-Forwarded-Prefix of a reverse proxy, "/" without one. Only a request on the
// Unix socket is believed, anyone can send the header to the TCP port.
func basePath(r *http.Request) string {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || addr.Network() != "unix" {
		return "/"
	}
	prefix := r.Header.Get("X-Forwarded-Prefix")
	if !strings.HasPrefix(prefix, "/") {
		return "/"
	}
	// Clean folds a leading "//" too, which would be another host
	if p := path.Clean(prefix); p != "/" {
		return p + "/"
	}
	return "/"
}
