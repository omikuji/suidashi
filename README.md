# suidashi

English | [日本語](README.ja.md)

A CLI that pulls photos and videos off a camera connected over USB (GoPro for now) and then deletes from the camera **only the files whose copies were verified**.

GoPro and other MTP/PTP devices do not mount as a disk. They behave as a device that answers requests like "give me the file list" and "send me this file". suidashi speaks that protocol directly through libusb, so no vendor app is needed.

> Status: early. The PTP layer is unit-tested, but suidashi has not yet completed a transfer on a real camera. Try `-list` and `-keep` before letting it delete anything.

## Requirements

- Go 1.24+
- libusb (`brew install libusb` on macOS, `libusb-1.0-0-dev` on Debian/Ubuntu)

## Install

```sh
go install github.com/omikuji/suidashi/cmd/suidashi@latest
```

or build from source:

```sh
go build -o bin/suidashi ./cmd/suidashi
```

## Usage

```sh
suidashi -devices        # show detected devices
suidashi -list           # list files on the camera
suidashi -dry-run        # show what would be copied where; change nothing
suidashi                 # copy to ~/Downloads/<model>/<date>/, then ask before deleting
suidashi -keep           # copy only, never delete
suidashi -yes            # delete verified files without asking
suidashi -dest ~/Videos  # use another destination root
suidashi -device usb:1:7 # choose a device when several are connected
```

### macOS

macOS's `ptpcamerad` (used by Photos and Image Capture) often grabs the camera first. If you see `usb interface is in use by another process`, quit Photos and Image Capture, then run:

```sh
killall ptpcamerad; suidashi
```

## Safety

- Each file is written to `<file>.part`, fsynced, size-checked against what the device reports, then renamed.
- Only verified files are deleted from the device: freshly copied ones, or ones already present at the destination with the same size. Failed files and files of unknown size stay on the camera.
- Deletion asks for confirmation unless `-yes` is given.
- If a different file with the same name already exists, the copy is saved as `name (1).ext`.

## Layout

```
cmd/suidashi/      CLI
device/            device abstraction (Device / Driver / Registry)
ptp/               PTP/MTP protocol, transport independent, unit-tested
internal/usbx/     USB transport over libusb
drivers/ptpusb/    generic PTP/MTP-over-USB driver, specialised through Profiles
drivers/gopro/     GoPro profile (vendor ID 0x2672, files under DCIM/)
transfer/          copy and verification engine
```

### Adding a device

- **PTP/MTP devices** (other cameras): write a `ptpusb.Profile`, following `drivers/gopro`. It says which vendor IDs to match and which files to pull.
- **Other transports** (Wi-Fi/HTTP, SD cards, ...): implement `device.Driver` and `device.Device`.
- Then add the driver to `registry()` in `cmd/suidashi/main.go`. When several drivers match the same device, the one with the highest `Priority` wins.

Pull requests for new devices are welcome.

## License

MIT
