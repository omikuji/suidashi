// Package usbx enumerates USB devices and opens a PTP/MTP bulk pipe on them.
package usbx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/gousb"
)

// DeviceInfo is what drivers match on, read from descriptors without opening.
type DeviceInfo struct {
	Bus, Address    int
	Vendor, Product uint16
	// StillImage is true when the device has a PTP/MTP (class 6) interface.
	StillImage bool
	// Serial is the USB serial number, read for still-image devices only.
	Serial string
}

// Key identifies the physical device for de-duplication across drivers and
// transports: "serial:<serial>" when known, else the USB bus position.
func (d DeviceInfo) Key() string {
	if d.Serial != "" {
		return "serial:" + d.Serial
	}
	return fmt.Sprintf("usb:%d:%d", d.Bus, d.Address)
}

func (d DeviceInfo) String() string {
	return fmt.Sprintf("%04x:%04x (bus %d, address %d)", d.Vendor, d.Product, d.Bus, d.Address)
}

// Enumerate lists connected devices.
func Enumerate() ([]DeviceInfo, error) {
	ctx := gousb.NewContext()
	defer ctx.Close()
	var out []DeviceInfo
	devs, err := ctx.OpenDevices(func(desc *gousb.DeviceDesc) bool {
		_, ok := findPTP(desc)
		out = append(out, DeviceInfo{
			Bus: desc.Bus, Address: desc.Address,
			Vendor: uint16(desc.Vendor), Product: uint16(desc.Product),
			StillImage: ok,
		})
		// Open only cameras, to read their serial number. Opening does not
		// claim any interface, so it works while another process uses them.
		return ok
	})
	for _, d := range devs {
		serial, _ := d.SerialNumber()
		for i := range out {
			if out[i].Bus == d.Desc.Bus && out[i].Address == d.Desc.Address {
				out[i].Serial = serial
			}
		}
		d.Close()
	}
	return out, err
}

type ptpIface struct {
	cfg, iface, alt int
	in, out         int
}

func findPTP(desc *gousb.DeviceDesc) (ptpIface, bool) {
	for _, cfg := range desc.Configs {
		for _, it := range cfg.Interfaces {
			for _, alt := range it.AltSettings {
				if alt.Class != gousb.ClassImage {
					continue
				}
				p := ptpIface{cfg: cfg.Number, iface: it.Number, alt: alt.Alternate, in: -1, out: -1}
				for _, ep := range alt.Endpoints {
					if ep.TransferType != gousb.TransferTypeBulk {
						continue
					}
					if ep.Direction == gousb.EndpointDirectionIn {
						p.in = ep.Number
					} else {
						p.out = ep.Number
					}
				}
				if p.in >= 0 && p.out >= 0 {
					return p, true
				}
			}
		}
	}
	return ptpIface{}, false
}

// ErrBusy means another process holds the device's interface. On macOS this
// is usually ptpcamerad (Image Capture / Photos).
var ErrBusy = errors.New("usb interface is in use by another process")

// Transport is a PTP pipe over USB bulk endpoints. It implements ptp.Transport.
type Transport struct {
	ctx   *gousb.Context
	dev   *gousb.Device
	cfg   *gousb.Config
	iface *gousb.Interface
	in    *gousb.InEndpoint
	out   *gousb.OutEndpoint
	// Timeout bounds every single bulk transfer.
	Timeout time.Duration

	Manufacturer, Product, Serial string
}

// busyRetry is how long OpenPTP keeps trying while another process holds the
// interface, e.g. while Photos or Image Capture lets go of a camera.
const busyRetry = 3 * time.Second

// OpenPTP claims the PTP interface of the device described by info.
func OpenPTP(info DeviceInfo) (*Transport, error) {
	deadline := time.Now().Add(busyRetry)
	for {
		t := &Transport{ctx: gousb.NewContext(), Timeout: 30 * time.Second}
		err := t.open(info)
		if err == nil {
			return t, nil
		}
		t.Close()
		if !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (t *Transport) open(info DeviceInfo) (err error) {
	devs, oerr := t.ctx.OpenDevices(func(desc *gousb.DeviceDesc) bool {
		return desc.Bus == info.Bus && desc.Address == info.Address
	})
	for _, d := range devs[min(1, len(devs)):] {
		d.Close()
	}
	if len(devs) == 0 {
		if oerr != nil {
			return fmt.Errorf("open %s: %w", info, oerr)
		}
		return fmt.Errorf("open %s: device disappeared", info)
	}
	t.dev = devs[0]
	t.Manufacturer, _ = t.dev.Manufacturer()
	t.Product, _ = t.dev.Product()
	t.Serial, _ = t.dev.SerialNumber()

	p, ok := findPTP(t.dev.Desc)
	if !ok {
		return fmt.Errorf("%s has no PTP/MTP interface", info)
	}
	if t.cfg, err = t.dev.Config(p.cfg); err != nil {
		return wrapBusy(fmt.Errorf("select config %d: %w", p.cfg, err))
	}
	if t.iface, err = t.cfg.Interface(p.iface, p.alt); err != nil {
		return wrapBusy(fmt.Errorf("claim interface %d: %w", p.iface, err))
	}
	if t.in, err = t.iface.InEndpoint(p.in); err != nil {
		return err
	}
	t.out, err = t.iface.OutEndpoint(p.out)
	return err
}

func wrapBusy(err error) error {
	// gousb formats libusb errors with %v, so errors.Is cannot see them.
	msg := err.Error()
	if errors.Is(err, gousb.ErrorAccess) || errors.Is(err, gousb.ErrorBusy) ||
		strings.Contains(msg, gousb.ErrorAccess.Error()) || strings.Contains(msg, gousb.ErrorBusy.Error()) {
		return fmt.Errorf("%w: %v", ErrBusy, err)
	}
	return err
}

func (t *Transport) Send(ctx context.Context, p []byte) error {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	n, err := t.out.WriteContext(ctx, p)
	if err == nil && n != len(p) {
		err = fmt.Errorf("short write: %d of %d bytes", n, len(p))
	}
	return err
}

func (t *Transport) Recv(ctx context.Context, p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()
	return t.in.ReadContext(ctx, p)
}

func (t *Transport) Close() error {
	if t.iface != nil {
		t.iface.Close()
	}
	var errs []error
	if t.cfg != nil {
		errs = append(errs, t.cfg.Close())
	}
	if t.dev != nil {
		errs = append(errs, t.dev.Close())
	}
	if t.ctx != nil {
		errs = append(errs, t.ctx.Close())
	}
	return errors.Join(errs...)
}
