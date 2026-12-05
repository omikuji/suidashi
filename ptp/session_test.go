package ptp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// fakeTransport replays bulk-in transfers. Each queued transfer is split into
// Recv calls the way libusb does it: a call returns at most len(p) bytes.
type fakeTransport struct {
	sent [][]byte
	in   [][]byte
}

func (f *fakeTransport) Send(_ context.Context, p []byte) error {
	f.sent = append(f.sent, append([]byte(nil), p...))
	return nil
}

func (f *fakeTransport) Recv(_ context.Context, p []byte) (int, error) {
	if len(f.in) == 0 {
		return 0, errors.New("no more data")
	}
	cur := f.in[0]
	n := copy(p, cur)
	if n == len(cur) {
		f.in = f.in[1:]
	} else {
		f.in[0] = cur[n:]
	}
	return n, nil
}

func (f *fakeTransport) Close() error { return nil }

func container(typ, code uint16, tid uint32, length uint32, payload []byte) []byte {
	b := make([]byte, headerLen, headerLen+len(payload))
	le := binary.LittleEndian
	le.PutUint32(b[0:], length)
	le.PutUint16(b[4:], typ)
	le.PutUint16(b[6:], code)
	le.PutUint32(b[8:], tid)
	return append(b, payload...)
}

func ok(tid uint32) []byte { return container(typeResponse, uint16(RespOK), tid, headerLen, nil) }

func newSession(t *testing.T, f *fakeTransport) *Session {
	t.Helper()
	f.in = append([][]byte{ok(0)}, f.in...)
	s, err := OpenSession(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGetObjectLargerThanBuffer(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), (bufSize*2+1000)/16)
	data := container(typeData, uint16(OpGetObject), 1, uint32(headerLen+len(payload)), payload)
	f := &fakeTransport{in: [][]byte{data, ok(1)}}
	s := newSession(t, f)

	var got bytes.Buffer
	if err := s.GetObject(context.Background(), 42, &got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d", got.Len(), len(payload))
	}
}

func TestDataFollowedByZeroLengthPacket(t *testing.T) {
	payload := bytes.Repeat([]byte{7}, 512-headerLen)
	data := container(typeData, uint16(OpGetObject), 1, 512, payload)
	f := &fakeTransport{in: [][]byte{data, {}, ok(1)}}
	s := newSession(t, f)

	var got bytes.Buffer
	if err := s.GetObject(context.Background(), 1, &got); err != nil {
		t.Fatal(err)
	}
	if got.Len() != len(payload) {
		t.Fatalf("got %d bytes, want %d", got.Len(), len(payload))
	}
}

func TestUnknownLengthEndsOnShortTransfer(t *testing.T) {
	payload := bytes.Repeat([]byte{1}, bufSize+100)
	data := container(typeData, uint16(OpGetObject), 1, unknownLen, payload)
	f := &fakeTransport{in: [][]byte{data, ok(1)}}
	s := newSession(t, f)

	var got bytes.Buffer
	if err := s.GetObject(context.Background(), 1, &got); err != nil {
		t.Fatal(err)
	}
	if got.Len() != len(payload) {
		t.Fatalf("got %d bytes, want %d", got.Len(), len(payload))
	}
}

func TestErrorResponse(t *testing.T) {
	f := &fakeTransport{in: [][]byte{container(typeResponse, uint16(RespAccessDenied), 1, headerLen, nil)}}
	s := newSession(t, f)

	err := s.DeleteObject(context.Background(), 5)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != RespAccessDenied {
		t.Fatalf("want AccessDenied, got %v", err)
	}
	cmd := f.sent[len(f.sent)-1]
	if op := binary.LittleEndian.Uint16(cmd[6:]); op != uint16(OpDeleteObject) {
		t.Fatalf("sent op 0x%04X", op)
	}
}

func TestParseObjectInfo(t *testing.T) {
	var b bytes.Buffer
	le := binary.LittleEndian
	w := func(v any) { _ = binary.Write(&b, le, v) }
	str := func(s string) {
		u := append([]uint16{}, []uint16(utf16Of(s))...)
		u = append(u, 0)
		b.WriteByte(byte(len(u)))
		w(u)
	}
	w(uint32(0x00010001)) // storage
	w(uint16(0x300B))     // format MP4
	w(uint16(0))          // protection
	w(uint32(12345))      // size
	w(uint16(0))
	for range 6 {
		w(uint32(0))
	}
	w(uint32(9)) // parent
	w(uint16(0))
	w(uint32(0))
	w(uint32(0))
	str("GX010001.MP4")
	str("20261205T103000")
	str("")
	str("")

	oi, err := parseObjectInfo(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if oi.Filename != "GX010001.MP4" || oi.CompressedSize != 12345 || oi.ParentObject != 9 {
		t.Fatalf("unexpected %+v", oi)
	}
	if tm := oi.Time(); tm.Year() != 2026 || tm.Hour() != 10 {
		t.Fatalf("time %v", tm)
	}
}

func utf16Of(s string) []uint16 {
	var u []uint16
	for _, r := range s {
		u = append(u, uint16(r))
	}
	return u
}
