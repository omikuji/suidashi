package ptp

import (
	"encoding/binary"
	"errors"
	"time"
	"unicode/utf16"
)

var errShort = errors.New("ptp: dataset truncated")

// decoder reads little-endian PTP datasets. The first error sticks.
type decoder struct {
	b   []byte
	err error
}

func (d *decoder) take(n int) []byte {
	if d.err != nil {
		return nil
	}
	if len(d.b) < n {
		d.err = errShort
		return nil
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

func (d *decoder) u8() uint8 {
	if v := d.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (d *decoder) u16() uint16 {
	if v := d.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (d *decoder) u32() uint32 {
	if v := d.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (d *decoder) u64() uint64 {
	if v := d.take(8); v != nil {
		return binary.LittleEndian.Uint64(v)
	}
	return 0
}

// str reads a PTP string: a uint8 character count (including the terminating
// NUL) followed by UTF-16LE code units.
func (d *decoder) str() string {
	n := int(d.u8())
	if n == 0 {
		return ""
	}
	raw := d.take(2 * n)
	if raw == nil {
		return ""
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

func (d *decoder) u16s() []uint16 {
	n := d.u32()
	if d.err != nil || int64(n)*2 > int64(len(d.b)) {
		d.err = errShort
		return nil
	}
	out := make([]uint16, n)
	for i := range out {
		out[i] = d.u16()
	}
	return out
}

func (d *decoder) u32s() []uint32 {
	n := d.u32()
	if d.err != nil || int64(n)*4 > int64(len(d.b)) {
		d.err = errShort
		return nil
	}
	out := make([]uint32, n)
	for i := range out {
		out[i] = d.u32()
	}
	return out
}

// DeviceInfo is the GetDeviceInfo dataset (only the useful fields).
type DeviceInfo struct {
	VendorExtensionID   uint32
	VendorExtensionDesc string
	Operations          []uint16
	Manufacturer        string
	Model               string
	DeviceVersion       string
	SerialNumber        string
}

// Supports reports whether the device advertises op.
func (di *DeviceInfo) Supports(op OpCode) bool {
	for _, o := range di.Operations {
		if o == uint16(op) {
			return true
		}
	}
	return false
}

func parseDeviceInfo(b []byte) (*DeviceInfo, error) {
	d := &decoder{b: b}
	di := &DeviceInfo{}
	d.u16() // StandardVersion
	di.VendorExtensionID = d.u32()
	d.u16() // VendorExtensionVersion
	di.VendorExtensionDesc = d.str()
	d.u16() // FunctionalMode
	di.Operations = d.u16s()
	d.u16s() // EventsSupported
	d.u16s() // DevicePropertiesSupported
	d.u16s() // CaptureFormats
	d.u16s() // ImageFormats
	di.Manufacturer = d.str()
	di.Model = d.str()
	di.DeviceVersion = d.str()
	di.SerialNumber = d.str()
	return di, d.err
}

// ObjectInfo is the GetObjectInfo dataset (only the useful fields).
type ObjectInfo struct {
	StorageID        uint32
	Format           uint16
	CompressedSize   uint32 // 0xFFFFFFFF when the object is 4 GiB or larger
	ParentObject     uint32
	Filename         string
	CaptureDate      string
	ModificationDate string
}

func parseObjectInfo(b []byte) (*ObjectInfo, error) {
	d := &decoder{b: b}
	oi := &ObjectInfo{}
	oi.StorageID = d.u32()
	oi.Format = d.u16()
	d.u16() // ProtectionStatus
	oi.CompressedSize = d.u32()
	d.u16() // ThumbFormat
	d.u32() // ThumbCompressedSize
	d.u32() // ThumbPixWidth
	d.u32() // ThumbPixHeight
	d.u32() // ImagePixWidth
	d.u32() // ImagePixHeight
	d.u32() // ImageBitDepth
	oi.ParentObject = d.u32()
	d.u16() // AssociationType
	d.u32() // AssociationDesc
	d.u32() // SequenceNumber
	oi.Filename = d.str()
	oi.CaptureDate = d.str()
	oi.ModificationDate = d.str()
	return oi, d.err
}

// Time returns the capture date, falling back to the modification date. PTP
// dates are "YYYYMMDDThhmmss" with optional tenths and zone; without a zone
// they are local time on the device, which we take as local time here.
func (oi *ObjectInfo) Time() time.Time {
	for _, s := range []string{oi.CaptureDate, oi.ModificationDate} {
		if t, ok := parsePTPTime(s); ok {
			return t
		}
	}
	return time.Time{}
}

func parsePTPTime(s string) (time.Time, bool) {
	if len(s) < 15 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102T150405", s[:15], time.Local)
	if err != nil || t.Year() < 1980 {
		return time.Time{}, false
	}
	return t, true
}
