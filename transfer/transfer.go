// Package transfer copies files off a device and decides which of them are
// safe to delete afterwards.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/omikuji/suidashi/device"
)

// Status of one file after Pull.
type Status int

const (
	Copied         Status = iota // downloaded now and size matched
	AlreadyPresent               // an identical-size file was already at the destination
	Planned                      // dry run: would be copied
	Failed
)

func (s Status) String() string {
	return [...]string{"copied", "already present", "planned", "failed"}[s]
}

// Result of pulling one object.
type Result struct {
	Object    device.Object
	LocalPath string
	Status    Status
	Err       error
}

// Verified reports whether a local copy of known, matching size exists, which
// is the condition for deleting the object from the device.
func (r Result) Verified() bool {
	return (r.Status == Copied || r.Status == AlreadyPresent) && r.Object.Size >= 0
}

// Layout returns the destination path of obj, relative to Options.Dest.
// It overrides the device's own layout (see device.Layouter).
type Layout func(info device.Info, obj device.Object) string

// DefaultLayout is "<model>/<YYYY-MM-DD>/<file name>".
func DefaultLayout(info device.Info, obj device.Object) string {
	model := sanitize(info.Model)
	if model == "" {
		model = "device"
	}
	day := "unknown-date"
	if !obj.ModTime.IsZero() {
		day = obj.ModTime.Format("2006-01-02")
	}
	return filepath.Join(model, day, sanitize(obj.Name))
}

func sanitize(s string) string {
	s = strings.TrimSpace(s)
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r < 0x20 {
			return '_'
		}
		return r
	}, s)
}

// Options for Pull.
type Options struct {
	Dest   string
	Layout Layout // nil means DefaultLayout
	DryRun bool
	// Progress receives human readable progress; nil disables it.
	Progress io.Writer
	// Live redraws a progress line while copying (for terminals). Otherwise
	// only one line per finished file is written.
	Live bool
}

// Pull copies objs from dev. It never touches the device's files; deleting is
// a separate, explicit step on the verified results.
func Pull(ctx context.Context, dev device.Device, objs []device.Object, opt Options) []Result {
	info := dev.Info()
	layout := opt.Layout
	if layout == nil {
		if l, ok := dev.(device.Layouter); ok {
			layout = func(_ device.Info, o device.Object) string { return l.Layout(o) }
		} else {
			layout = DefaultLayout
		}
	}
	results := make([]Result, 0, len(objs))
	for i, o := range objs {
		if ctx.Err() != nil {
			results = append(results, Result{Object: o, Status: Failed, Err: ctx.Err()})
			continue
		}
		dst := filepath.Join(opt.Dest, layout(info, o))
		r := Result{Object: o, LocalPath: dst}

		if fi, err := os.Stat(dst); err == nil {
			if o.Size >= 0 && fi.Size() == o.Size {
				r.Status = AlreadyPresent
				results = append(results, r)
				logf(opt.Progress, "[%d/%d] %s: already present, skipped\n", i+1, len(objs), o.Path)
				continue
			}
			dst = uniqueName(dst)
			r.LocalPath = dst
		}

		if opt.DryRun {
			r.Status = Planned
			results = append(results, r)
			logf(opt.Progress, "[%d/%d] %s -> %s (%s)\n", i+1, len(objs), o.Path, dst, HumanBytes(o.Size))
			continue
		}

		label := fmt.Sprintf("[%d/%d] %s", i+1, len(objs), o.Path)
		if err := copyOne(ctx, dev, o, dst, label, opt.Progress, opt.Live); err != nil {
			r.Status = Failed
			r.Err = err
			logf(opt.Progress, "%s: FAILED: %v\n", label, err)
		} else {
			r.Status = Copied
		}
		results = append(results, r)
	}
	return results
}

func copyOne(ctx context.Context, dev device.Device, o device.Object, dst, label string, progress io.Writer, live bool) (err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(part)
		}
	}()

	pw := newProgressWriter(f, label, o.Size, progress, live)
	if err := dev.Download(ctx, o, pw); err != nil {
		pw.finish(false)
		return err
	}
	pw.finish(true)
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fi, err := os.Stat(part)
	if err != nil {
		return err
	}
	if o.Size >= 0 && fi.Size() != o.Size {
		return fmt.Errorf("size mismatch: device reports %d bytes, got %d", o.Size, fi.Size())
	}
	if _, err := os.Lstat(dst); err == nil {
		return errors.New("destination appeared while copying: " + dst)
	}
	if err := os.Rename(part, dst); err != nil {
		return err
	}
	if !o.ModTime.IsZero() {
		_ = os.Chtimes(dst, time.Now(), o.ModTime)
	}
	return nil
}

// uniqueName turns "a/GX01.MP4" into "a/GX01 (1).MP4", "a/GX01 (2).MP4", ...
func uniqueName(p string) string {
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Lstat(c); errors.Is(err, os.ErrNotExist) {
			return c
		}
	}
}

func logf(w io.Writer, format string, args ...any) {
	if w != nil {
		fmt.Fprintf(w, format, args...)
	}
}
