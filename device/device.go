// Package device defines the abstraction every supported source (camera,
// recorder, card reader, ...) implements. The transfer engine and the CLI only
// talk to these interfaces, so adding a new kind of device means adding a new
// Driver, nothing else.
package device

import (
	"context"
	"errors"
	"io"
	"sort"
	"time"
)

// Object is one file on a device.
type Object struct {
	// ID is an opaque, driver-specific identifier (e.g. a PTP object handle).
	ID string
	// Path is the slash-separated path on the device, e.g. "DCIM/100GOPRO/GX010001.MP4".
	Path string
	// Name is the base file name.
	Name string
	// Size in bytes, or -1 when the device cannot tell. Files of unknown size
	// are never deleted from the device, because the copy cannot be verified.
	Size int64
	// ModTime is the capture/modification time reported by the device (zero if unknown).
	ModTime time.Time
}

// Info describes a connected device.
type Info struct {
	Driver       string
	Manufacturer string
	Model        string
	Serial       string
	// ReadOnly devices (optical discs, ...) cannot delete files. After a
	// complete, verified copy they are ejected instead, if they support it.
	ReadOnly bool
}

// ErrReadOnly is returned by Delete on read-only devices.
var ErrReadOnly = errors.New("device is read-only")

// Layouter is implemented by devices that choose where their files are
// stored, relative to the destination root. Without it, files are grouped by
// model and capture date.
type Layouter interface {
	Layout(obj Object) string
}

// Ejecter is implemented by devices with removable media.
type Ejecter interface {
	Eject(ctx context.Context) error
}

// Device is an opened source of files.
type Device interface {
	Info() Info
	// List returns the files the driver considers worth pulling.
	List(ctx context.Context) ([]Object, error)
	// Download writes the full contents of obj to w.
	Download(ctx context.Context, obj Object, w io.Writer) error
	// Delete removes obj from the device.
	Delete(ctx context.Context, obj Object) error
	Close() error
}

// Candidate is a device a driver found but has not opened yet.
type Candidate struct {
	// Key identifies the physical device (e.g. "usb:1:7"). When several drivers
	// can handle the same Key, the one with the highest Priority wins.
	Key      string
	Driver   string
	Priority int
	// Label is a human readable description for listings.
	Label string
	Open  func(ctx context.Context) (Device, error)
}

// Driver finds devices it knows how to talk to.
type Driver interface {
	Name() string
	Probe(ctx context.Context) ([]Candidate, error)
}

// Registry holds the drivers available to the program.
type Registry struct {
	drivers []Driver
}

// NewRegistry returns a registry with the given drivers.
func NewRegistry(drivers ...Driver) *Registry {
	return &Registry{drivers: drivers}
}

// Probe asks every driver for candidates and keeps, per physical device, the
// most specific driver. Errors from individual drivers are joined and returned
// alongside whatever candidates were found.
func (r *Registry) Probe(ctx context.Context) ([]Candidate, error) {
	best := map[string]Candidate{}
	var errs []error
	for _, d := range r.drivers {
		cands, err := d.Probe(ctx)
		if err != nil {
			errs = append(errs, err)
		}
		for _, c := range cands {
			if cur, ok := best[c.Key]; !ok || c.Priority > cur.Priority {
				best[c.Key] = c
			}
		}
	}
	out := make([]Candidate, 0, len(best))
	for _, c := range best {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, errors.Join(errs...)
}
