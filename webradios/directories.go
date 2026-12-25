package webradios

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"sync"
)

// Directories are the directories to search, by name.
type Directories map[string]Directory

// Names are the names of the directories, sorted.
func (d Directories) Names() []string {
	return slices.Sorted(maps.Keys(d))
}

// Search searches the webradios of directory. It fails with ErrUnknownDirectory
// for one that is not there.
func (d Directories) Search(ctx context.Context, directory string, q Query) (found []Webradio, more bool, err error) {
	dir, err := d.get(directory)
	if err != nil {
		return nil, false, err
	}
	return dir.Search(ctx, q)
}

// FilterValues lists the values of a filter of directory, failing as Search does.
func (d Directories) FilterValues(ctx context.Context, directory string, f Filter, q FilterQuery) (values []FilterValue, more bool, err error) {
	dir, err := d.get(directory)
	if err != nil {
		return nil, false, err
	}
	return dir.FilterValues(ctx, f, q)
}

// ReportPlay tells the directories asking for it that w is played, and waits for
// their answers. A failure is only logged.
func (d Directories) ReportPlay(ctx context.Context, w Webradio) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for name, dir := range d {
		reporter, ok := dir.(PlayReporter)
		if !ok {
			continue
		}
		wg.Go(func() {
			if err := reporter.ReportPlay(ctx, w); err != nil {
				log.Printf("warning: failed to report the play of %s to %s: %v", w.URL, name, err)
			}
		})
	}
}

func (d Directories) get(name string) (Directory, error) {
	dir, ok := d[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, ErrUnknownDirectory)
	}
	return dir, nil
}
