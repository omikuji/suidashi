package ptp

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Container types.
const (
	typeCommand  uint16 = 1
	typeData     uint16 = 2
	typeResponse uint16 = 3
)

const (
	headerLen = 12
	// bufSize is the bulk-in buffer. It must be a multiple of the endpoint's
	// max packet size (512 for high speed, 1024 for super speed).
	bufSize = 1 << 20
	// unknownLen marks a data container of 4 GiB or more: its end is signalled
	// by a short packet instead.
	unknownLen = 0xFFFFFFFF
)

type header struct {
	length uint32
	typ    uint16
	code   uint16
	tid    uint32
}

func parseHeader(b []byte) (header, error) {
	if len(b) < headerLen {
		return header{}, fmt.Errorf("ptp: short container (%d bytes)", len(b))
	}
	le := binary.LittleEndian
	return header{
		length: le.Uint32(b[0:]),
		typ:    le.Uint16(b[4:]),
		code:   le.Uint16(b[6:]),
		tid:    le.Uint32(b[8:]),
	}, nil
}

// Session is an open PTP session. Operations are serialised.
type Session struct {
	t       Transport
	mu      sync.Mutex
	nextTID uint32
	buf     []byte
}

// OpenSession opens session 1 on the device behind t.
func OpenSession(ctx context.Context, t Transport) (*Session, error) {
	s := &Session{t: t, buf: make([]byte, bufSize)}
	_, err := s.transact(ctx, OpOpenSession, []uint32{1}, nil)
	var pe *Error
	if errors.As(err, &pe) && pe.Code == RespSessionAlreadyOpen {
		// A previous run died without closing; start over cleanly.
		if _, err = s.transact(ctx, OpCloseSession, nil, nil); err == nil {
			_, err = s.transact(ctx, OpOpenSession, []uint32{1}, nil)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	return s, nil
}

// Close ends the session and closes the transport.
func (s *Session) Close(ctx context.Context) error {
	_, err := s.transact(ctx, OpCloseSession, nil, nil)
	return errors.Join(err, s.t.Close())
}

func (s *Session) DeviceInfo(ctx context.Context) (*DeviceInfo, error) {
	var b bytes.Buffer
	if _, err := s.transact(ctx, OpGetDeviceInfo, nil, &b); err != nil {
		return nil, err
	}
	return parseDeviceInfo(b.Bytes())
}

func (s *Session) StorageIDs(ctx context.Context) ([]uint32, error) {
	var b bytes.Buffer
	if _, err := s.transact(ctx, OpGetStorageIDs, nil, &b); err != nil {
		return nil, err
	}
	d := &decoder{b: b.Bytes()}
	ids := d.u32s()
	return ids, d.err
}

// ObjectHandles lists objects in storage whose parent is parent (RootParent
// for the top level). format 0 means any format.
func (s *Session) ObjectHandles(ctx context.Context, storage uint32, format uint16, parent uint32) ([]uint32, error) {
	var b bytes.Buffer
	if _, err := s.transact(ctx, OpGetObjectHandles, []uint32{storage, uint32(format), parent}, &b); err != nil {
		return nil, err
	}
	d := &decoder{b: b.Bytes()}
	hs := d.u32s()
	return hs, d.err
}

func (s *Session) ObjectInfo(ctx context.Context, handle uint32) (*ObjectInfo, error) {
	var b bytes.Buffer
	if _, err := s.transact(ctx, OpGetObjectInfo, []uint32{handle}, &b); err != nil {
		return nil, err
	}
	return parseObjectInfo(b.Bytes())
}

// ObjectSize64 reads the MTP ObjectSize property, needed for files of 4 GiB or more.
func (s *Session) ObjectSize64(ctx context.Context, handle uint32) (uint64, error) {
	var b bytes.Buffer
	if _, err := s.transact(ctx, OpGetObjectPropValue, []uint32{handle, uint32(PropObjectSize)}, &b); err != nil {
		return 0, err
	}
	d := &decoder{b: b.Bytes()}
	v := d.u64()
	return v, d.err
}

// GetObject streams the object's contents into w.
func (s *Session) GetObject(ctx context.Context, handle uint32, w io.Writer) error {
	_, err := s.transact(ctx, OpGetObject, []uint32{handle}, w)
	return err
}

func (s *Session) DeleteObject(ctx context.Context, handle uint32) error {
	_, err := s.transact(ctx, OpDeleteObject, []uint32{handle, 0}, nil)
	return err
}

// transact runs one operation: command phase, optional device-to-host data
// phase streamed into data, response phase. It returns the response params.
func (s *Session) transact(ctx context.Context, op OpCode, params []uint32, data io.Writer) ([]uint32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tid := s.nextTID
	if op == OpOpenSession {
		tid = 0 // mandated by the spec; numbering restarts at 1 afterwards
	}
	s.nextTID = tid + 1

	le := binary.LittleEndian
	cmd := make([]byte, headerLen+4*len(params))
	le.PutUint32(cmd[0:], uint32(len(cmd)))
	le.PutUint16(cmd[4:], typeCommand)
	le.PutUint16(cmd[6:], uint16(op))
	le.PutUint32(cmd[8:], tid)
	for i, p := range params {
		le.PutUint32(cmd[headerLen+4*i:], p)
	}
	if err := s.t.Send(ctx, cmd); err != nil {
		return nil, fmt.Errorf("ptp: send 0x%04X: %w", uint16(op), err)
	}

	n, err := s.recvContainer(ctx)
	if err != nil {
		return nil, err
	}
	h, err := parseHeader(s.buf[:n])
	if err != nil {
		return nil, err
	}

	if h.typ == typeData {
		if h.tid != tid {
			return nil, fmt.Errorf("ptp: data for transaction %d, expected %d", h.tid, tid)
		}
		if err := s.readData(ctx, h, n, data); err != nil {
			return nil, err
		}
		if n, err = s.recvContainer(ctx); err != nil {
			return nil, err
		}
		if h, err = parseHeader(s.buf[:n]); err != nil {
			return nil, err
		}
	}

	if h.typ != typeResponse {
		return nil, fmt.Errorf("ptp: expected response container, got type %d", h.typ)
	}
	if h.tid != tid {
		return nil, fmt.Errorf("ptp: response for transaction %d, expected %d", h.tid, tid)
	}
	end := min(int(h.length), n)
	var resp []uint32
	for off := headerLen; off+4 <= end; off += 4 {
		resp = append(resp, le.Uint32(s.buf[off:]))
	}
	if code := RespCode(h.code); code != RespOK {
		return resp, &Error{Op: op, Code: code}
	}
	return resp, nil
}

// recvContainer reads the next non-empty transfer. Zero-length packets that
// terminate a data phase whose size is a multiple of the packet size are skipped.
func (s *Session) recvContainer(ctx context.Context) (int, error) {
	for range 3 {
		n, err := s.t.Recv(ctx, s.buf)
		if err != nil {
			return 0, fmt.Errorf("ptp: recv: %w", err)
		}
		if n > 0 {
			return n, nil
		}
	}
	return 0, errors.New("ptp: device sent only empty packets")
}

// readData consumes a data phase whose first transfer (n bytes) is in s.buf.
func (s *Session) readData(ctx context.Context, h header, n int, w io.Writer) error {
	if w == nil {
		w = io.Discard
	}
	unknown := h.length == unknownLen
	total := int64(h.length)

	got := int64(n)
	chunk := s.buf[headerLen:n]
	for {
		if !unknown && got > total {
			chunk = chunk[:int64(len(chunk))-(got-total)]
		}
		if _, err := w.Write(chunk); err != nil {
			return err
		}
		if unknown {
			if n < len(s.buf) { // short packet: end of transfer
				return nil
			}
		} else if got >= total {
			return nil
		}

		var err error
		n, err = s.t.Recv(ctx, s.buf)
		if err != nil {
			return fmt.Errorf("ptp: recv data: %w", err)
		}
		if n == 0 && !unknown {
			return fmt.Errorf("ptp: data phase ended early (%d of %d bytes)", got, total)
		}
		got += int64(n)
		chunk = s.buf[:n]
	}
}
