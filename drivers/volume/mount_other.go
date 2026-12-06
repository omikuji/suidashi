//go:build !darwin

package volume

import (
	"context"
	"errors"
)

// Volume discovery is only implemented for macOS so far.
func mounted(context.Context) ([]Volume, error) { return nil, nil }

func eject(context.Context, Volume) error { return errors.New("eject is not supported on this OS") }
