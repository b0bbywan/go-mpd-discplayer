package tuner

import (
	"context"
	"sync"
)

// addContexts are the contexts the media are added and played with, by device
// path or mount name. Each lasts until the medium goes away: everything done
// for it meanwhile, by a device event or the web API, ends with it.
type addContexts struct {
	mu   sync.Mutex
	adds map[string]addContext
}

type addContext struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// context returns the context of the medium name, a new one under parent
// unless one is still running.
func (a *addContexts) context(parent context.Context, name string) context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if add, ok := a.adds[name]; ok && add.ctx.Err() == nil {
		return add.ctx
	}
	if a.adds == nil {
		a.adds = make(map[string]addContext)
	}
	ctx, cancel := context.WithCancel(parent)
	a.adds[name] = addContext{ctx, cancel}
	return ctx
}

// cancel ends the context of the medium name, which is going away. The next
// call to context starts a new one.
func (a *addContexts) cancel(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if add, ok := a.adds[name]; ok {
		add.cancel()
		delete(a.adds, name)
	}
}

// cancelAll ends the contexts of all the media.
func (a *addContexts) cancelAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, add := range a.adds {
		add.cancel()
	}
	clear(a.adds)
}
