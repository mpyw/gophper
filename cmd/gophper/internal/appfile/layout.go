package appfile

import (
	"encoding/binary"
	"errors"
	"io"
)

// Formats of an executable.
const (
	layoutELF = iota
	layoutPE
	//declscope:shared // app.go
	layoutMachO
)

// layout is what matters of an executable's format.
//
//declscope:shared // app.go
type layout struct {
	format int
	// end is where an app ends: at the signature, or at the end of the file.
	end   int64
	macho *machO
}

//declscope:shared // app.go
func layoutOf(exe io.ReaderAt, size int64) (layout, error) {
	head := make([]byte, 4096)
	n, err := exe.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return layout{}, err
	}
	head = head[:n]
	switch {
	case len(head) >= 64 && string(head[:4]) == "\x7fELF":
		return layout{format: layoutELF, end: size}, nil
	case len(head) >= 64 && string(head[:2]) == "MZ":
		end, err := layoutPEEnd(head, size)
		return layout{format: layoutPE, end: end}, err
	case len(head) >= 32 && binary.LittleEndian.Uint32(head) == machOMagic:
		m, err := machORead(exe, size)
		if err != nil {
			return layout{}, err
		}
		return layout{format: layoutMachO, end: m.dataEnd, macho: m}, nil
	}
	return layout{}, errors.New("it is no executable for Linux, macOS or Windows")
}

// layoutPEEnd returns where the table of certificates starts, which signtool
// puts at the end of the file, or size without one.
func layoutPEEnd(head []byte, size int64) (int64, error) {
	bad := errors.New("a malformed executable for Windows")
	le := binary.LittleEndian
	pe := int(le.Uint32(head[60:]))
	if pe < 0 || pe+24+112 > len(head) || string(head[pe:pe+4]) != "PE\x00\x00" {
		return 0, bad
	}
	optional := head[pe+24:]
	directories := 96
	if le.Uint16(optional) == 0x20b { // PE32+
		directories = 112
	}
	const certificates = 4
	at := directories + certificates*8
	if len(optional) < at+8 || le.Uint32(optional[directories-4:]) <= certificates {
		return size, nil
	}
	start, length := int64(le.Uint32(optional[at:])), int64(le.Uint32(optional[at+4:]))
	switch {
	case length == 0:
		return size, nil
	case start+length > size:
		return 0, bad
	}
	return start, nil
}
