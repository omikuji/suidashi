package volume

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// mounted lists volumes under /Volumes with what diskutil knows about them.
func mounted(ctx context.Context) ([]Volume, error) {
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil, err
	}
	var out []Volume
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || e.Type()&os.ModeSymlink != 0 {
			continue // hidden mounts, and the "Macintosh HD" link to /
		}
		v, err := info(ctx, filepath.Join("/Volumes", e.Name()))
		if err != nil || v.MountPoint == "" {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

func info(ctx context.Context, mount string) (Volume, error) {
	plist, err := exec.CommandContext(ctx, "diskutil", "info", "-plist", mount).Output()
	if err != nil {
		return Volume{}, err
	}
	conv := exec.CommandContext(ctx, "plutil", "-convert", "json", "-o", "-", "-")
	conv.Stdin = bytes.NewReader(plist)
	js, err := conv.Output()
	if err != nil {
		return Volume{}, err
	}
	var r struct {
		MountPoint       string
		VolumeName       string
		DeviceIdentifier string
		FilesystemType   string
		OpticalMediaType string
		MediaName        string
		BusProtocol      string
		Ejectable        bool
		WritableVolume   bool
	}
	if err := json.Unmarshal(js, &r); err != nil {
		return Volume{}, err
	}
	return Volume{
		MountPoint: r.MountPoint, Name: r.VolumeName, Device: r.DeviceIdentifier,
		Filesystem: r.FilesystemType, Optical: r.OpticalMediaType, Media: r.MediaName,
		Bus: r.BusProtocol, Ejectable: r.Ejectable, Writable: r.WritableVolume,
	}, nil
}

func eject(ctx context.Context, v Volume) error {
	out, err := exec.CommandContext(ctx, "diskutil", "eject", v.Device).CombinedOutput()
	if err != nil {
		return fmt.Errorf("diskutil eject %s: %v: %s", v.Device, err, strings.TrimSpace(string(out)))
	}
	return nil
}
