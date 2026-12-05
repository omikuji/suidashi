package gopro

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

const sampleList = `{"id":"1","media":[{"d":"100GOPRO","fs":[
 {"n":"GX010001.MP4","cre":"1764930600","mod":"1764930700","s":"1234567"},
 {"n":"G0020005.JPG","cre":"1764930600","mod":"1764930600","g":"2","b":"5","l":"8","m":["7"],"s":"999"}
]}]}`

func TestList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sampleList))
	}))
	defer srv.Close()
	d := &httpDevice{c: &client{base: srv.URL, hc: srv.Client()}}

	objs, err := d.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 4 {
		t.Fatalf("want 1 video + 3 group photos, got %d: %+v", len(objs), objs)
	}
	v := objs[0]
	if v.ID != "100GOPRO/GX010001.MP4" || v.Path != "DCIM/100GOPRO/GX010001.MP4" || v.Size != 1234567 {
		t.Fatalf("video: %+v", v)
	}
	// 1764930600 = 2025-12-05 10:30:00 "UTC", which the camera means as local time.
	if tm := v.ModTime; tm.Hour() != 10 || tm.Minute() != 30 || tm.Day() != 5 {
		t.Fatalf("time %v", tm)
	}
	var names []string
	for _, o := range objs[1:] {
		names = append(names, o.Name)
		if o.Size != -1 {
			t.Fatalf("group photo must have unknown size: %+v", o)
		}
	}
	if want := "[G0020005.JPG G0020006.JPG G0020008.JPG]"; fmtSlice(names) != want {
		t.Fatalf("group names %s, want %s", fmtSlice(names), want)
	}
}

func fmtSlice(s []string) string {
	out := "["
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out + "]"
}
