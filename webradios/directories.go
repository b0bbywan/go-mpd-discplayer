package webradios

import (
	"context"
	"fmt"
)

// Directories are the directories to search, by name.
type Directories map[string]Directory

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

func (d Directories) get(name string) (Directory, error) {
	dir, ok := d[name]
	if !ok {
		return nil, fmt.Errorf("%s: %w", name, ErrUnknownDirectory)
	}
	return dir, nil
}
