// Command suidashi copies media off cameras connected over USB and, once every
// copy is verified, deletes it from the camera.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/omikuji/suidashi/device"
	"github.com/omikuji/suidashi/drivers/gopro"
	"github.com/omikuji/suidashi/drivers/ptpusb"
	"github.com/omikuji/suidashi/drivers/volume"
	"github.com/omikuji/suidashi/internal/usbx"
	"github.com/omikuji/suidashi/transfer"
)

// registry lists every supported device family. Add new drivers here.
func registry() *device.Registry {
	return device.NewRegistry(
		gopro.HTTPDriver(), // Open GoPro API over the USB network link (preferred)
		gopro.USBDriver(),  // MTP fallback
		ptpusb.Generic(),
		volume.Optical(), // CDs, DVDs, Blu-ray discs mounted by the OS
	)
}

func main() { os.Exit(run()) }

func run() int {
	home, _ := os.UserHomeDir()
	var (
		dest        = flag.String("dest", filepath.Join(home, "Downloads"), "destination root (cameras: <dest>/<model>/<date>/, discs: <dest>/<disc name> [id]/)")
		listDevices = flag.Bool("devices", false, "list detected devices and exit")
		listFiles   = flag.Bool("list", false, "list files on the device and exit")
		dryRun      = flag.Bool("dry-run", false, "show what would be copied; change nothing")
		keep        = flag.Bool("keep", false, "copy only; leave the device as it is (no delete, no eject)")
		yes         = flag.Bool("yes", false, "delete verified files from the device without asking")
		pick        = flag.String("device", "", "device key to use when several are connected (see -devices)")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: suidashi [flags]\n\nCopy everything off a connected camera or disc. Then delete the verified\ncopies from the camera, or eject the disc.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cands, err := registry().Probe(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	if *listDevices {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tDRIVER\tDEVICE")
		for _, c := range cands {
			fmt.Fprintf(w, "%s\t%s\t%s\n", c.Key, c.Driver, c.Label)
		}
		w.Flush()
		return 0
	}

	cand, err := choose(cands, *pick)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	dev, err := cand.Open(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		if errors.Is(err, usbx.ErrBusy) && runtime.GOOS == "darwin" {
			fmt.Fprintln(os.Stderr, "hint: macOS's ptpcamerad (Photos/Image Capture) holds the camera's MTP interface.\nQuit Photos and Image Capture; if it persists, stop it with: killall -9 ptpcamerad")
		}
		return 1
	}
	defer dev.Close()
	info := dev.Info()
	desc := strings.TrimSpace(info.Manufacturer + " " + info.Model)
	if info.Serial != "" {
		desc += " (serial " + info.Serial + ")"
	}
	fmt.Fprintf(os.Stderr, "%s via %s driver\n", desc, info.Driver)

	objs, err := dev.List(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	var total int64
	for _, o := range objs {
		total += max(o.Size, 0)
	}
	fmt.Fprintf(os.Stderr, "%d files, %s\n", len(objs), transfer.HumanBytes(total))

	if *listFiles {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
		for _, o := range objs {
			fmt.Fprintf(w, "%s\t %s\t %s\t\n", transfer.HumanBytes(o.Size), o.ModTime.Format("2006-01-02 15:04"), o.Path)
		}
		w.Flush()
		return 0
	}
	if len(objs) == 0 {
		return 0
	}

	results := transfer.Pull(ctx, dev, objs, transfer.Options{
		Dest:     *dest,
		DryRun:   *dryRun,
		Progress: os.Stderr,
		Live:     isTerminal(os.Stderr),
	})

	var verified []transfer.Result
	counts := map[transfer.Status]int{}
	for _, r := range results {
		counts[r.Status]++
		if r.Verified() {
			verified = append(verified, r)
		}
	}
	fmt.Fprintf(os.Stderr, "\ncopied %d, already present %d, failed %d -> %s\n",
		counts[transfer.Copied], counts[transfer.AlreadyPresent], counts[transfer.Failed], *dest)
	failed := counts[transfer.Failed] > 0

	if *dryRun || *keep || ctx.Err() != nil {
		return exitCode(failed)
	}
	if info.ReadOnly {
		return finishReadOnly(ctx, dev, failed)
	}
	if len(verified) == 0 {
		return exitCode(failed)
	}
	if failed {
		fmt.Fprintln(os.Stderr, "files that failed stay on the device.")
	}
	if !*yes && !confirm(fmt.Sprintf("delete %d verified files from %s? [y/N] ", len(verified), info.Model)) {
		fmt.Fprintln(os.Stderr, "nothing deleted.")
		return exitCode(failed)
	}

	deleted := 0
	for _, r := range verified {
		if err := dev.Delete(ctx, r.Object); err != nil {
			fmt.Fprintf(os.Stderr, "delete %s: %v\n", r.Object.Path, err)
			failed = true
			continue
		}
		deleted++
	}
	fmt.Fprintf(os.Stderr, "deleted %d files from the device.\n", deleted)
	return exitCode(failed)
}

// finishReadOnly ejects media that cannot be cleaned up, once every file on
// it has a verified copy, so the next disc can go in.
func finishReadOnly(ctx context.Context, dev device.Device, failed bool) int {
	if failed {
		fmt.Fprintln(os.Stderr, "not ejecting: some files failed. Clean the disc and run suidashi again; copied files are kept and skipped.")
		return 1
	}
	ej, ok := dev.(device.Ejecter)
	if !ok {
		return 0
	}
	if err := ej.Eject(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "eject:", err)
		return 1
	}
	fmt.Fprintln(os.Stderr, "all files copied and verified; ejected.")
	return 0
}

func choose(cands []device.Candidate, key string) (device.Candidate, error) {
	if key != "" {
		for _, c := range cands {
			if c.Key == key {
				return c, nil
			}
		}
		return device.Candidate{}, fmt.Errorf("no device %q (see -devices)", key)
	}
	switch len(cands) {
	case 0:
		return device.Candidate{}, errors.New("no supported device found; is the camera on and connected, or a disc inserted?")
	case 1:
		return cands[0], nil
	default:
		return device.Candidate{}, errors.New("several devices found; pick one with -device (see -devices)")
	}
}

func confirm(prompt string) bool {
	fmt.Fprint(os.Stderr, prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "y" || a == "yes"
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func exitCode(failed bool) int {
	if failed {
		return 1
	}
	return 0
}
