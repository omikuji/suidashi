// Package ptp implements the subset of PTP (ISO 15740) and its MTP extension
// needed to list, download and delete files. It is transport agnostic: the USB
// binding lives elsewhere and is plugged in through Transport.
package ptp

import (
	"context"
	"fmt"
)

// OpCode is a PTP operation code.
type OpCode uint16

const (
	OpGetDeviceInfo    OpCode = 0x1001
	OpOpenSession      OpCode = 0x1002
	OpCloseSession     OpCode = 0x1003
	OpGetStorageIDs    OpCode = 0x1004
	OpGetObjectHandles OpCode = 0x1007
	OpGetObjectInfo    OpCode = 0x1008
	OpGetObject        OpCode = 0x1009
	OpDeleteObject     OpCode = 0x100B
	// MTP extension.
	OpGetObjectPropValue OpCode = 0x9803
)

// RespCode is a PTP response code.
type RespCode uint16

const (
	RespOK                 RespCode = 0x2001
	RespGeneralError       RespCode = 0x2002
	RespSessionNotOpen     RespCode = 0x2003
	RespOperationNotSupp   RespCode = 0x2005
	RespStoreNotAvailable  RespCode = 0x2013
	RespObjectWriteProt    RespCode = 0x200D
	RespAccessDenied       RespCode = 0x200F
	RespDeviceBusy         RespCode = 0x2019
	RespSessionAlreadyOpen RespCode = 0x201E
)

var respNames = map[RespCode]string{
	RespOK:                 "OK",
	RespGeneralError:       "GeneralError",
	RespSessionNotOpen:     "SessionNotOpen",
	RespOperationNotSupp:   "OperationNotSupported",
	RespStoreNotAvailable:  "StoreNotAvailable",
	RespObjectWriteProt:    "ObjectWriteProtected",
	RespAccessDenied:       "AccessDenied",
	RespDeviceBusy:         "DeviceBusy",
	RespSessionAlreadyOpen: "SessionAlreadyOpen",
}

func (c RespCode) String() string {
	if n, ok := respNames[c]; ok {
		return n
	}
	return fmt.Sprintf("0x%04X", uint16(c))
}

// Object formats and properties.
const (
	FormatAssociation uint16 = 0x3001 // folder
	PropObjectSize    uint16 = 0xDC04 // MTP, uint64
)

// RootParent asks GetObjectHandles for the objects at the root of a storage.
const RootParent uint32 = 0xFFFFFFFF

// Error is a non-OK response from the device.
type Error struct {
	Op   OpCode
	Code RespCode
}

func (e *Error) Error() string {
	return fmt.Sprintf("ptp: operation 0x%04X failed: %s", uint16(e.Op), e.Code)
}

// Transport moves raw PTP containers. For USB, Send is one bulk-out transfer
// and Recv is one bulk-in transfer: it returns early on a short packet, so a
// return value smaller than len(p) marks the end of a transfer.
type Transport interface {
	Send(ctx context.Context, p []byte) error
	Recv(ctx context.Context, p []byte) (int, error)
	Close() error
}
