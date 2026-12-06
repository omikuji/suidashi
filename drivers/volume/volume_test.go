package volume

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/omikuji/suidashi/device"
)

func TestDisc(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("A/IMG_0001.JPG", "first")
	write("B/IMG_0001.JPG", "second!")
	write(".fseventsd/junk", "x")
	write("._IMG", "x")

	d := &volDevice{v: Volume{MountPoint: root, Name: "Audio CD"}, p: Profile{Name: "disc", ReadOnly: true}}
	objs, err := d.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 || objs[0].Path != "A/IMG_0001.JPG" || objs[1].Path != "B/IMG_0001.JPG" {
		t.Fatalf("objects: %+v", objs)
	}

	// The same name in different folders must not collide.
	l0, l1 := d.Layout(objs[0]), d.Layout(objs[1])
	if l0 == l1 || filepath.Dir(filepath.Dir(l0)) != d.folder {
		t.Fatalf("layout %q %q (folder %q)", l0, l1, d.folder)
	}

	var b bytes.Buffer
	if err := d.Download(context.Background(), objs[1], &b); err != nil || b.String() != "second!" {
		t.Fatalf("download %q %v", b.String(), err)
	}
	if err := d.Delete(context.Background(), objs[0]); !errors.Is(err, device.ErrReadOnly) {
		t.Fatalf("delete on read-only media: %v", err)
	}
	if _, err := d.open(device.Object{ID: "../etc/passwd"}); err == nil {
		t.Fatal("path escaping the volume was accepted")
	}
}

func TestFolderNameDistinguishesDiscs(t *testing.T) {
	a := []device.Object{{Path: "1 Track.aiff", Size: 100}}
	b := []device.Object{{Path: "1 Track.aiff", Size: 200}}
	if folderName("Audio CD", a) == folderName("Audio CD", b) {
		t.Fatal("different discs with the same name share a folder")
	}
	if folderName("Audio CD", a) != folderName("Audio CD", a) {
		t.Fatal("the same disc must map to the same folder")
	}
}
