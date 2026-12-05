// Package ptpusb is the shared driver for devices that speak PTP/MTP over USB.
// Device-specific drivers (GoPro, other cameras, ...) are Profiles of it: they
// choose which devices they claim and which files are worth pulling.
package ptpusb

import (
	"context"
	"fmt"
	"io"
	"path"
	"strconv"

	"github.com/omikuji/suidashi/device"
	"github.com/omikuji/suidashi/internal/usbx"
	"github.com/omikuji/suidashi/ptp"
)

// Profile customises the generic driver for a family of devices.
type Profile struct {
	// Name of the driver, shown to users.
	Name string
	// Priority over other drivers matching the same device; higher wins.
	Priority int
	// Match decides whether this profile handles the device.
	Match func(usbx.DeviceInfo) bool
	// Include filters the files offered for transfer. nil keeps everything.
	Include func(device.Object) bool
}

// Generic handles any USB device with a PTP/MTP interface, with the lowest priority.
func Generic() device.Driver {
	return New(Profile{
		Name:  "ptp",
		Match: func(d usbx.DeviceInfo) bool { return d.StillImage },
	})
}

// New returns a driver for p.
func New(p Profile) device.Driver { return &driver{p: p} }

type driver struct{ p Profile }

func (d *driver) Name() string { return d.p.Name }

func (d *driver) Probe(context.Context) ([]device.Candidate, error) {
	infos, err := usbx.Enumerate()
	var out []device.Candidate
	for _, info := range infos {
		if !d.p.Match(info) {
			continue
		}
		out = append(out, device.Candidate{
			Key:      info.Key(),
			Driver:   d.p.Name,
			Priority: d.p.Priority,
			Label:    "USB " + info.String(),
			Open: func(ctx context.Context) (device.Device, error) {
				return open(ctx, info, d.p)
			},
		})
	}
	if err != nil {
		err = fmt.Errorf("%s: enumerate usb: %w", d.p.Name, err)
	}
	return out, err
}

type ptpDevice struct {
	s    *ptp.Session
	info device.Info
	p    Profile
}

func open(ctx context.Context, info usbx.DeviceInfo, p Profile) (device.Device, error) {
	t, err := usbx.OpenPTP(info)
	if err != nil {
		return nil, err
	}
	s, err := ptp.OpenSession(ctx, t)
	if err != nil {
		t.Close()
		return nil, err
	}
	dev := &ptpDevice{s: s, p: p, info: device.Info{
		Driver:       p.Name,
		Manufacturer: t.Manufacturer,
		Model:        t.Product,
		Serial:       t.Serial,
	}}
	// Prefer what the device says over PTP; the USB strings are a fallback.
	if di, err := s.DeviceInfo(ctx); err == nil {
		if di.Manufacturer != "" {
			dev.info.Manufacturer = di.Manufacturer
		}
		if di.Model != "" {
			dev.info.Model = di.Model
		}
		if di.SerialNumber != "" {
			dev.info.Serial = di.SerialNumber
		}
	}
	return dev, nil
}

func (d *ptpDevice) Info() device.Info { return d.info }

func (d *ptpDevice) Close() error { return d.s.Close(context.Background()) }

func (d *ptpDevice) List(ctx context.Context) ([]device.Object, error) {
	ids, err := d.s.StorageIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list storages: %w", err)
	}
	var stores []uint32
	for _, id := range ids {
		if id&0xFFFF != 0 { // low half 0 means "no media in this slot"
			stores = append(stores, id)
		}
	}
	var out []device.Object
	for _, sid := range stores {
		prefix := ""
		if len(stores) > 1 {
			prefix = fmt.Sprintf("storage-%08X", sid)
		}
		if err := d.walk(ctx, sid, ptp.RootParent, prefix, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (d *ptpDevice) walk(ctx context.Context, storage, parent uint32, dir string, out *[]device.Object) error {
	handles, err := d.s.ObjectHandles(ctx, storage, 0, parent)
	if err != nil {
		return fmt.Errorf("list %q: %w", dir, err)
	}
	for _, h := range handles {
		oi, err := d.s.ObjectInfo(ctx, h)
		if err != nil {
			return fmt.Errorf("object info %d: %w", h, err)
		}
		p := path.Join(dir, oi.Filename)
		if oi.Format == ptp.FormatAssociation {
			if err := d.walk(ctx, storage, h, p, out); err != nil {
				return err
			}
			continue
		}
		size := int64(oi.CompressedSize)
		if oi.CompressedSize == 0xFFFFFFFF {
			size = -1
			if v, err := d.s.ObjectSize64(ctx, h); err == nil {
				size = int64(v)
			}
		}
		obj := device.Object{
			ID:      strconv.FormatUint(uint64(h), 10),
			Path:    p,
			Name:    oi.Filename,
			Size:    size,
			ModTime: oi.Time(),
		}
		if d.p.Include == nil || d.p.Include(obj) {
			*out = append(*out, obj)
		}
	}
	return nil
}

func handleOf(o device.Object) (uint32, error) {
	h, err := strconv.ParseUint(o.ID, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("bad object id %q", o.ID)
	}
	return uint32(h), nil
}

func (d *ptpDevice) Download(ctx context.Context, o device.Object, w io.Writer) error {
	h, err := handleOf(o)
	if err != nil {
		return err
	}
	return d.s.GetObject(ctx, h, w)
}

func (d *ptpDevice) Delete(ctx context.Context, o device.Object) error {
	h, err := handleOf(o)
	if err != nil {
		return err
	}
	return d.s.DeleteObject(ctx, h)
}
