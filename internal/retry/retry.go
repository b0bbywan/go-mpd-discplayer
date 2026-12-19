// Package retry polls an operation until it succeeds or a timeout expires.
package retry

import (
	"context"
	"time"
)

// Until calls fn right away, then every interval, until it returns nil,
// timeout expires or ctx ends. It returns the last error of fn on timeout,
// and the error of ctx once it has ended, without calling fn again.
func Until(ctx context.Context, timeout, interval time.Duration, fn func() error) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	deadline := time.After(timeout)
	for {
		// Checked here too: select picks at random when fn outlasts interval
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-deadline:
			return err
		}
	}
}
