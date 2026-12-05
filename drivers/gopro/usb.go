// Package gopro handles GoPro cameras connected over USB.
package gopro

import (
	"strings"

	"github.com/omikuji/suidashi/device"
	"github.com/omikuji/suidashi/drivers/ptpusb"
	"github.com/omikuji/suidashi/internal/usbx"
)

// VendorID is GoPro's USB vendor ID.
const VendorID = 0x2672

// USBDriver returns the GoPro MTP driver. It takes precedence over the generic PTP
// driver and only offers camera media (everything under DCIM/).
func USBDriver() device.Driver {
	return ptpusb.New(ptpusb.Profile{
		Name:     "gopro-mtp",
		Priority: 10,
		Match: func(d usbx.DeviceInfo) bool {
			return d.Vendor == VendorID && d.StillImage
		},
		Include: func(o device.Object) bool {
			return strings.HasPrefix(strings.ToUpper(o.Path), "DCIM/")
		},
	})
}
