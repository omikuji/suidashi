package gopro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/omikuji/suidashi/device"
)

// HTTPDriver talks to GoPro cameras through the Open GoPro HTTP API over the
// network link the camera exposes on USB (USB NCM). Unlike MTP, this does not
// compete with the OS for the camera (macOS's ptpcamerad holds the MTP
// interface), so it is preferred when available.
func HTTPDriver() device.Driver { return &httpDriver{} }

type httpDriver struct{}

func (*httpDriver) Name() string { return "gopro-http" }

// A wired GoPro puts the host on 172.2X.1YZ.0/24 and itself at .51.
func cameraAddrs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			ones, _ := ipn.Mask.Size()
			if ip == nil || ones != 24 || ip[0] != 172 || ip[1] < 20 || ip[1] > 29 || ip[2] < 100 || ip[2] > 199 || ip[3] == 51 {
				continue
			}
			out = append(out, fmt.Sprintf("%d.%d.%d.51", ip[0], ip[1], ip[2]))
		}
	}
	return out
}

type cameraInfo struct {
	ModelName    string `json:"model_name"`
	SerialNumber string `json:"serial_number"`
	Firmware     string `json:"firmware_version"`
}

func (d *httpDriver) Probe(ctx context.Context) ([]device.Candidate, error) {
	var out []device.Candidate
	for _, ip := range cameraAddrs() {
		c := &client{base: "http://" + ip + ":8080", hc: &http.Client{Timeout: 2 * time.Second}}
		var ver struct {
			Version string `json:"version"`
		}
		if err := c.getJSON(ctx, "/gopro/version", &ver); err != nil || ver.Version == "" {
			continue
		}
		var info cameraInfo
		_ = c.getJSON(ctx, "/gopro/camera/info", &info) // Open GoPro 2.0+
		key := "gopro-http:" + ip
		if info.SerialNumber != "" {
			key = "serial:" + info.SerialNumber
		}
		model := info.ModelName
		if model == "" {
			model = "GoPro"
		}
		out = append(out, device.Candidate{
			Key:      key,
			Driver:   "gopro-http",
			Priority: 20,
			Label:    fmt.Sprintf("%s via USB network %s (Open GoPro %s)", model, ip, ver.Version),
			Open: func(ctx context.Context) (device.Device, error) {
				return openHTTP(ctx, ip, info)
			},
		})
	}
	return out, nil
}

type client struct {
	base string
	hc   *http.Client
}

func (c *client) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

func (c *client) getJSON(ctx context.Context, path string, v any) error {
	resp, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if v == nil {
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

type httpDevice struct {
	c    *client // short requests
	dl   *client // downloads: no overall timeout
	info device.Info
}

func openHTTP(ctx context.Context, ip string, ci cameraInfo) (device.Device, error) {
	base := "http://" + ip + ":8080"
	d := &httpDevice{
		c: &client{base: base, hc: &http.Client{Timeout: 30 * time.Second}},
		dl: &client{base: base, hc: &http.Client{Transport: &http.Transport{
			ResponseHeaderTimeout: 30 * time.Second,
		}}},
		info: device.Info{Driver: "gopro-http", Manufacturer: "GoPro", Model: ci.ModelName, Serial: ci.SerialNumber},
	}
	if d.info.Model == "" {
		d.info.Model = "GoPro"
	}
	// Take control from the camera's own UI so it does not change state
	// under us. Older firmware may not know this command; that is fine.
	_ = d.c.getJSON(ctx, "/gopro/camera/control/wired_usb?p=1", nil)
	return d, nil
}

func (d *httpDevice) Info() device.Info { return d.info }

func (d *httpDevice) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return d.c.getJSON(ctx, "/gopro/camera/control/wired_usb?p=0", nil)
}

// str accepts a JSON string or number; the camera sends numbers as strings.
type str string

func (s *str) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var v string
		err := json.Unmarshal(b, &v)
		*s = str(v)
		return err
	}
	*s = str(b)
	return nil
}

type mediaList struct {
	Media []struct {
		D  string `json:"d"`
		Fs []struct {
			N   string `json:"n"`
			Cre str    `json:"cre"`
			Mod str    `json:"mod"`
			S   str    `json:"s"`
			// Grouped photos (burst, time lapse) are one entry covering
			// files B..L of group G, except those listed in M.
			G str   `json:"g"`
			B str   `json:"b"`
			L str   `json:"l"`
			M []str `json:"m"`
		} `json:"fs"`
	} `json:"media"`
}

// cameraTime converts a media list timestamp. GoPro stores the camera's local
// wall-clock time as if it were UTC.
func cameraTime(s str) time.Time {
	n, err := strconv.ParseInt(string(s), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	u := time.Unix(n, 0).UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second(), 0, time.Local)
}

func (d *httpDevice) List(ctx context.Context) ([]device.Object, error) {
	var ml mediaList
	if err := d.c.getJSON(ctx, "/gopro/media/list", &ml); err != nil {
		return nil, fmt.Errorf("media list: %w", err)
	}
	var out []device.Object
	for _, dir := range ml.Media {
		for _, f := range dir.Fs {
			t := cameraTime(f.Cre)
			if t.IsZero() {
				t = cameraTime(f.Mod)
			}
			if f.G != "" && f.B != "" && f.L != "" {
				out = append(out, expandGroup(dir.D, f.N, f.B, f.L, f.M, t)...)
				continue
			}
			size, err := strconv.ParseInt(string(f.S), 10, 64)
			if err != nil {
				size = -1
			}
			id := dir.D + "/" + f.N
			out = append(out, device.Object{ID: id, Path: "DCIM/" + id, Name: f.N, Size: size, ModTime: t})
		}
	}
	return out, nil
}

// expandGroup lists the files of a photo group named like G0010001.JPG
// (group 001, index 0001). Per-file sizes are not reported, so they are -1:
// such files are copied but never deleted automatically.
func expandGroup(dir, first string, b, l str, missing []str, t time.Time) []device.Object {
	bi, err1 := strconv.Atoi(string(b))
	li, err2 := strconv.Atoi(string(l))
	dot := strings.LastIndexByte(first, '.')
	if err1 != nil || err2 != nil || len(first) < 8 || dot < 8 {
		return []device.Object{{ID: dir + "/" + first, Path: "DCIM/" + dir + "/" + first, Name: first, Size: -1, ModTime: t}}
	}
	skip := map[int]bool{}
	for _, m := range missing {
		if v, err := strconv.Atoi(string(m)); err == nil {
			skip[v] = true
		}
	}
	prefix, ext := first[:4], first[dot:]
	var out []device.Object
	for i := bi; i <= li; i++ {
		if skip[i] {
			continue
		}
		n := fmt.Sprintf("%s%04d%s", prefix, i, ext)
		out = append(out, device.Object{ID: dir + "/" + n, Path: "DCIM/" + dir + "/" + n, Name: n, Size: -1, ModTime: t})
	}
	return out
}

func (d *httpDevice) Download(ctx context.Context, o device.Object, w io.Writer) error {
	resp, err := d.dl.get(ctx, "/videos/DCIM/"+o.ID)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return err
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return fmt.Errorf("short download: %d of %d bytes", n, resp.ContentLength)
	}
	return nil
}

func (d *httpDevice) Delete(ctx context.Context, o device.Object) error {
	if strings.ContainsAny(o.ID, "?&# ") {
		return errors.New("unexpected characters in file path: " + o.ID)
	}
	// Deleting a video also removes its .LRV proxy and .THM thumbnail.
	return d.c.getJSON(ctx, "/gopro/media/delete/file?path="+o.ID, nil)
}
