package cmd

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"

	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// WebradioDirectories are the names of the directories to search, sorted.
func (t *Tuner) WebradioDirectories() []string {
	return slices.Sorted(maps.Keys(t.player.Directories))
}

// SearchWebradios searches the webradios of directory.
func (t *Tuner) SearchWebradios(ctx context.Context, directory string, q webradios.Query) (found []webradios.Webradio, more bool, err error) {
	d, err := t.webradioDirectory(directory)
	if err != nil {
		return nil, false, err
	}
	return d.Search(ctx, q)
}

// WebradioFilterValues lists the values of a filter of directory.
func (t *Tuner) WebradioFilterValues(ctx context.Context, directory string, f webradios.Filter, q webradios.FilterQuery) (values []webradios.FilterValue, more bool, err error) {
	d, err := t.webradioDirectory(directory)
	if err != nil {
		return nil, false, err
	}
	return d.FilterValues(ctx, f, q)
}

func (t *Tuner) webradioDirectory(name string) (webradios.Directory, error) {
	d, ok := t.player.Directories[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, webradios.ErrUnknownDirectory)
	}
	return d, nil
}

// The webradios of the API. Each change reads the playlist again: another
// client may have changed it through MPD, or by hand.

func (t *Tuner) AddWebradio(w webradios.Webradio) (webradios.Webradio, error) {
	return w, t.changeWebradios(func(list []webradios.Webradio) ([]webradios.Webradio, error) {
		return webradios.Add(list, w)
	})
}

func (t *Tuner) UpdateWebradio(id string, w webradios.Webradio) (webradios.Webradio, error) {
	return w, t.changeWebradios(func(list []webradios.Webradio) ([]webradios.Webradio, error) {
		return webradios.Update(list, id, w)
	})
}

// PatchWebradio changes the webradio id as apply does, applied to the webradio
// read from the playlist, and returns it.
func (t *Tuner) PatchWebradio(id string, apply func(webradios.Webradio) (webradios.Webradio, error)) (webradios.Webradio, error) {
	var patched webradios.Webradio
	err := t.changeWebradios(func(list []webradios.Webradio) ([]webradios.Webradio, error) {
		i, err := webradios.Find(list, id)
		if err != nil {
			return nil, err
		}
		if patched, err = apply(list[i]); err != nil {
			return nil, err
		}
		return webradios.Update(list, id, patched)
	})
	return patched, err
}

func (t *Tuner) RemoveWebradio(id string) error {
	return t.changeWebradios(func(list []webradios.Webradio) ([]webradios.Webradio, error) {
		return webradios.Remove(list, id)
	})
}

// PlayWebradio plays the webradio id, from its place in the playlist: MPD then
// gives it the name the playlist holds.
func (t *Tuner) PlayWebradio(id string) error {
	t.plays.cancelAll()
	t.webradiosMu.Lock()
	defer t.webradiosMu.Unlock()
	list, err := t.readWebradios()
	if err != nil {
		return err
	}
	pos, err := webradios.Find(list, id)
	if err != nil {
		return err
	}
	return t.startWebradio(list[pos], func() error { return t.player.PlayWebradio(pos) })
}

// startWebradio starts w with start: every webradio the web API plays goes
// through it, saved or not.
func (t *Tuner) startWebradio(w webradios.Webradio, start func() error) error {
	if err := start(); err != nil {
		return err
	}
	t.reportPlay(w)
	return nil
}

// reportPlay tells the directories asking for it that w is played, without
// waiting for them: the playback does not depend on them.
func (t *Tuner) reportPlay(w webradios.Webradio) {
	for name, directory := range t.player.Directories {
		reporter, ok := directory.(webradios.PlayReporter)
		if !ok {
			continue
		}
		t.wg.Go(func() {
			if err := reporter.ReportPlay(t.ctx, w); err != nil {
				log.Printf("warning: failed to report the play of %s to %s: %v", w.URL, name, err)
			}
		})
	}
}

// changeWebradios writes the webradios change returns from the ones of the
// playlist.
func (t *Tuner) changeWebradios(change func([]webradios.Webradio) ([]webradios.Webradio, error)) error {
	t.webradiosMu.Lock()
	defer t.webradiosMu.Unlock()
	list, err := t.readWebradios()
	if err != nil {
		return err
	}
	if list, err = change(list); err != nil {
		return err
	}
	if err := t.player.Webradios.Write(list); err != nil {
		return err
	}
	t.store.SetWebradios(list)
	return nil
}

// refreshWebradios reads the webradios of the playlist into the state. On
// error the state keeps the previous list.
func (t *Tuner) refreshWebradios() {
	if t.player.Webradios == "" {
		return
	}
	t.webradiosMu.Lock()
	defer t.webradiosMu.Unlock()
	if _, err := t.readWebradios(); err != nil {
		log.Printf("warning: %v", err)
	}
}

// readWebradios reads the webradios of the playlist, and keeps them in the
// state.
func (t *Tuner) readWebradios() ([]webradios.Webradio, error) {
	if !t.isReady() {
		return nil, errNotReady
	}
	if t.player.Webradios == "" {
		return nil, webradios.ErrNoFolder
	}
	list, err := t.player.Webradios.Read()
	if err != nil {
		return nil, err
	}
	t.store.SetWebradios(list)
	return list, nil
}
