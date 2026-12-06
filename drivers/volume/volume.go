// Package volume pulls files from media the operating system has mounted as
// a file system: optical discs today, and memory cards or USB sticks through
// further Profiles.
package volume

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/omikuji/suidashi/device"
)

// Volume is a mounted file system as reported by the OS.
type Volume struct {
	MountPoint string
	Name       string
	// Device is the OS device identifier, e.g. "disk4" on macOS.
	Device     string
	Filesystem string // e.g. cd9660, udf, cddafs, msdos, exfat
	// Optical is the media type of optical discs ("CD-ROM", "DVD-ROM",
	// "BD-ROM", ...), empty for other media.
	Optical   string
	Media     string // drive or media name
	Bus       string // e.g. USB
	Ejectable bool
	Writable  bool
}

// Profile customises the driver for a kind of media.
type Profile struct {
	Name     string
	Priority int
	Match    func(Volume) bool
	// Include filters files; nil keeps everything except OS metadata.
	Include func(device.Object) bool
	// ReadOnly media are ejected after a verified copy instead of being
	// cleaned up file by file.
	ReadOnly bool
}

// opticalFS are file systems found on CDs, DVDs and Blu-ray discs. cddafs is
// macOS's view of an audio CD: one AIFF file per track.
var opticalFS = map[string]bool{"cd9660": true, "udf": true, "cddafs": true}

// Optical matches CDs, DVDs and Blu-ray discs (and attached ISO images).
// Their files are copied with the disc's folder structure intact, and the
// disc is ejected once every file is verified.
func Optical() device.Driver {
	return New(Profile{
		Name:     "disc",
		Priority: 10,
		Match: func(v Volume) bool {
			return v.Optical != "" || opticalFS[v.Filesystem]
		},
		ReadOnly: true,
	})
}

// New returns a driver for p.
func New(p Profile) device.Driver { return &driver{p: p} }

type driver struct{ p Profile }

func (d *driver) Name() string { return d.p.Name }

func (d *driver) Probe(ctx context.Context) ([]device.Candidate, error) {
	vols, err := mounted(ctx)
	var out []device.Candidate
	for _, v := range vols {
		if !d.p.Match(v) {
			continue
		}
		kind := v.Optical
		if kind == "" {
			kind = v.Filesystem
		}
		out = append(out, device.Candidate{
			Key:      "volume:" + v.Device,
			Driver:   d.p.Name,
			Priority: d.p.Priority,
			Label:    fmt.Sprintf("%s %q at %s", kind, v.Name, v.MountPoint),
			Open: func(context.Context) (device.Device, error) {
				return &volDevice{v: v, p: d.p}, nil
			},
		})
	}
	if err != nil {
		err = fmt.Errorf("%s: %w", d.p.Name, err)
	}
	return out, err
}

type volDevice struct {
	v Volume
	p Profile
	// folder is "<volume name> [<fingerprint>]", set by List.
	folder string
}

func (d *volDevice) Info() device.Info {
	return device.Info{
		Driver:       d.p.Name,
		Manufacturer: d.v.Media,
		Model:        d.v.Name,
		ReadOnly:     d.p.ReadOnly,
	}
}

func (d *volDevice) Close() error { return nil }

// skipped are OS metadata, not user data.
var skipped = map[string]bool{
	".Spotlight-V100": true, ".fseventsd": true, ".Trashes": true,
	".TemporaryItems": true, ".DocumentRevisions-V100": true,
	".DS_Store": true, "System Volume Information": true, "$RECYCLE.BIN": true,
}

func (d *volDevice) List(ctx context.Context) ([]device.Object, error) {
	root := d.v.MountPoint
	var out []device.Object
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name := e.Name()
		if p != root && (skipped[name] || strings.HasPrefix(name, "._")) {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() {
			return nil // directories, symlinks, devices
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		o := device.Object{ID: rel, Path: rel, Name: name, Size: fi.Size(), ModTime: fi.ModTime()}
		if d.p.Include == nil || d.p.Include(o) {
			out = append(out, o)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	d.folder = folderName(d.v.Name, out)
	return out, nil
}

// folderName gives each distinct disc its own folder, even when many discs
// share a name like "Audio CD", while the same disc always maps to the same
// folder so that an interrupted copy can be resumed.
func folderName(volume string, objs []device.Object) string {
	h := sha256.New()
	for _, o := range objs {
		fmt.Fprintf(h, "%s\x00%d\n", o.Path, o.Size)
	}
	name := sanitize(volume)
	if name == "" {
		name = "disc"
	}
	return fmt.Sprintf("%s [%s]", name, hex.EncodeToString(h.Sum(nil))[:8])
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r < 0x20 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
}

// Layout keeps the folder structure of the volume under its own folder.
func (d *volDevice) Layout(o device.Object) string {
	parts := strings.Split(o.Path, "/")
	for i, p := range parts {
		parts[i] = sanitize(p)
	}
	return filepath.Join(append([]string{d.folder}, parts...)...)
}

func (d *volDevice) open(o device.Object) (*os.File, error) {
	clean := path.Clean("/" + o.ID)[1:]
	if clean == "" || clean != o.ID {
		return nil, fmt.Errorf("bad path %q", o.ID)
	}
	return os.Open(filepath.Join(d.v.MountPoint, filepath.FromSlash(clean)))
}

func (d *volDevice) Download(ctx context.Context, o device.Object, w io.Writer) error {
	f, err := d.open(o)
	if err != nil {
		return err
	}
	defer f.Close()
	// Larger reads keep an optical drive streaming instead of seeking.
	buf := make([]byte, 4<<20)
	_, err = io.CopyBuffer(w, ctxReader{ctx, f}, buf)
	return err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (d *volDevice) Delete(ctx context.Context, o device.Object) error {
	if d.p.ReadOnly {
		return device.ErrReadOnly
	}
	f, err := d.open(o) // validates the path
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func (d *volDevice) Eject(ctx context.Context) error {
	if !d.v.Ejectable {
		return fmt.Errorf("%s is not ejectable", d.v.Name)
	}
	return eject(ctx, d.v)
}
