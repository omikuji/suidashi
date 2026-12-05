# suidashi

English | [日本語](README.ja.md)

A CLI that pulls photos and videos off a camera connected over USB (GoPro for now) and then deletes from the camera **only the files whose copies were verified**.

Cameras like GoPro do not mount as a disk. They answer requests such as "give me the file list" and "send me this file". suidashi speaks those protocols itself, so no vendor app is needed:

- **GoPro (HERO9 and later)**: the [Open GoPro](https://gopro.github.io/OpenGoPro/) HTTP API, over the network link the camera exposes on USB. No setup needed: plug in the camera and run suidashi.
- **Other PTP/MTP cameras**: PTP/MTP over USB through libusb. This is also the fallback for GoPros without Open GoPro.

> Status: early. Tested end to end (list, copy, verify, delete) with a GoPro HERO13 Black over USB on macOS. The PTP/MTP path is unit-tested but not yet proven on real hardware. On a new device, try `-list` and `-keep` before letting it delete anything.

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
suidashi -device serial:C35… # choose a device when several are connected
```

### macOS and MTP cameras

This only matters for the PTP/MTP path, not for GoPros on Open GoPro. macOS's `ptpcamerad` (the service behind Photos and Image Capture) claims MTP cameras as soon as they are plugged in, and only one program can use the interface at a time. If you see `usb interface is in use by another process`, quit Photos and Image Capture. If that is not enough, stop the service; macOS starts it again on its own:

```sh
killall -9 ptpcamerad; suidashi
```

## Safety

- Each file is written to `<file>.part`, fsynced, size-checked against what the device reports, then renamed. The file's modification time is set to the capture time.
- Only verified files are deleted from the device: freshly copied ones, or ones already present at the destination with the same size. Failed files and files of unknown size stay on the camera.
- Deletion asks for confirmation unless `-yes` is given.
- If a different file with the same name already exists, the copy is saved as `name (1).ext`.
- Running suidashi again is safe: files already copied are skipped, so an interrupted run can simply be repeated.
- GoPro: deleting a video also deletes its `.LRV` proxy and `.THM` thumbnail, which suidashi does not copy. Photos in bursts and time lapses are copied but never deleted automatically, because the camera does not report their individual sizes.

## Layout

```
cmd/suidashi/      CLI
device/            device abstraction (Device / Driver / Registry)
ptp/               PTP/MTP protocol, transport independent, unit-tested
internal/usbx/     USB transport over libusb
drivers/ptpusb/    generic PTP/MTP-over-USB driver, specialised through Profiles
drivers/gopro/     GoPro: Open GoPro HTTP driver, plus an MTP profile (vendor ID 0x2672, DCIM/)
transfer/          copy and verification engine
```

### Adding a device

- **PTP/MTP devices** (other cameras): write a `ptpusb.Profile`, following `drivers/gopro`. It says which vendor IDs to match and which files to pull.
- **Other transports** (Wi-Fi/HTTP, SD cards, ...): implement `device.Driver` and `device.Device`.
- Then add the driver to `registry()` in `cmd/suidashi/main.go`. Candidates are keyed by serial number when known, so one camera seen over several transports is listed once, and the driver with the highest `Priority` wins.

Pull requests for new devices are welcome.

## License

MIT
