package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// Player is the disc player driven by the API.
type Player interface {
	PlayDisc(drive string) error  // play the disc in drive, "" for the drive holding an audio disc
	StopDisc() error              // stop playback when the disc is playing
	ClearDisc() error             // stop the disc and remove its tracks from the queue
	EjectDisc(drive string) error // eject the disc in drive, "" for the drive holding one

	PlayMount(name string) error  // play a USB storage
	StopMount(name string) error  // stop playback when the USB storage is playing
	ClearMount(name string) error // stop the USB storage and remove its files from the queue
	EjectMount(name string) error // unmount a USB storage from MPD

	PlayStream(w webradios.Webradio) error // play a webradio, saved or not, from its URL

	AddWebradio(w webradios.Webradio) (webradios.Webradio, error)                                                    // save a webradio, wrapping webradios.ErrExists for its URL saved already
	UpdateWebradio(id string, w webradios.Webradio) (webradios.Webradio, error)                                      // replace the webradio id with w
	PatchWebradio(id string, apply func(webradios.Webradio) (webradios.Webradio, error)) (webradios.Webradio, error) // change the webradio id as apply does
	RemoveWebradio(id string) error                                                                                  // remove the webradio id
	PlayWebradio(id string) error                                                                                    // play the webradio id

	SearchWebradios(ctx context.Context, directory string, q webradios.Query) (found []webradios.Webradio, more bool, err error) // search a page of the webradios of directory, wrapping webradios.ErrUnknownDirectory or ErrUnavailable
	// WebradioFilterValues lists a page of the values of the filter f of directory,
	// wrapping webradios.ErrUnknownFilter, or an error of SearchWebradios.
	WebradioFilterValues(ctx context.Context, directory string, f webradios.Filter, q webradios.FilterQuery) (values []webradios.FilterValue, more bool, err error)

	Play() error     // resume playback, or start the queue again after a stop
	Pause() error    // pause playback, whatever is playing
	Next() error     // play the next song of the queue
	Previous() error // play the previous song of the queue
	Stop() error     // stop playback, whatever is playing

	State() state.State // the disc in the drive, the USB storages mounted in MPD, the playback and the webradios

	DiscCover(id string) (string, error)  // path of the cached cover of the disc id, wrapping fs.ErrNotExist without one
	SongCover(uri string) ([]byte, error) // cover of the song at uri in MPD, wrapping mpdplayer.ErrNoCover without one
}

type Config struct {
	Bind   string // TCP listen address
	Port   int    // TCP listen port, 0 → no TCP listener
	Socket string // Unix socket for a reverse proxy, "" → none
}

type Server struct {
	mux    *http.ServeMux
	config Config
}

func NewServer(cfg Config, player Player) *Server {
	server := &Server{
		mux:    http.NewServeMux(),
		config: cfg,
	}
	server.registerPlayerRoutes(player)
	server.registerSearchRoutes(player)
	return server
}

// HandleFunc registers a route next to the ones of the API, before Run.
func (s *Server) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	s.mux.HandleFunc(pattern, handler)
}

func (s *Server) Handler() http.Handler {
	return corsMiddleware(s.mux)
}

func (s *Server) Run(ctx context.Context) error {
	listeners, err := s.listen()
	if err != nil {
		return err
	}
	return s.serve(ctx, listeners)
}

// serve serves the API on listeners until ctx is done. When one listener
// fails, it shuts the others down and returns the error: as at startup, the
// API runs on all its listeners or not at all.
func (s *Server) serve(ctx context.Context, listeners []net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(_ net.Listener) context.Context { return ctx },
	}

	// Shutdown closes every listener, the Unix socket file included
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("[api] server shutdown error: %v", err)
		}
	}()

	errCh := make(chan error, len(listeners))
	var wg sync.WaitGroup
	for _, ln := range listeners {
		wg.Add(1)
		go func(ln net.Listener) {
			defer wg.Done()
			log.Printf("[api] http server running on %s", ln.Addr())
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("server %s: %w", ln.Addr(), err)
				cancel()
			}
		}(ln)
	}

	wg.Wait()
	close(errCh)
	return <-errCh
}

func (s *Server) listen() ([]net.Listener, error) {
	var listeners []net.Listener
	if s.config.Port > 0 {
		ln, err := net.Listen("tcp", net.JoinHostPort(s.config.Bind, strconv.Itoa(s.config.Port)))
		if err != nil {
			return nil, fmt.Errorf("failed to listen on %s:%d: %w", s.config.Bind, s.config.Port, err)
		}
		listeners = append(listeners, ln)
	}
	if s.config.Socket != "" {
		ln, err := listenUnix(s.config.Socket)
		if err != nil {
			closeAll(listeners)
			return nil, fmt.Errorf("failed to listen on %s: %w", s.config.Socket, err)
		}
		listeners = append(listeners, ln)
	}
	if len(listeners) == 0 {
		return nil, errors.New("no listener configured: set API.Port or API.Socket")
	}
	return listeners, nil
}

// listenUnix binds path, replacing a socket a crashed run left behind; any
// other file there is not ours to remove.
func listenUnix(path string) (net.Listener, error) {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSocket != 0 {
		_ = os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil { // the reverse proxy runs as us
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func closeAll(listeners []net.Listener) {
	for _, ln := range listeners {
		_ = ln.Close()
	}
}

// corsMiddleware allows any origin: the API is reached from browser apps
// served elsewhere, directly or through a reverse proxy.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}

		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
