//declscope:namespace machO

package appfile

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// machOMagic starts a 64-bit little-endian Mach-O file.
//
//declscope:shared // layout.go
const machOMagic = 0xfeedfacf

// machO is where a Mach-O file has the numbers that a longer one changes.
// Each field that ends in At is an offset in the file, or 0.
//
//declscope:shared // layout.go
type machO struct {
	// dataEnd is where the signature starts, or the end of the file.
	dataEnd int64
	// linkeditAt is the load command of __LINKEDIT, the last segment.
	//declscope:private
	linkeditAt int64
	//declscope:private
	linkeditFrom int64
	// symtabAt is LC_SYMTAB. The strings of the symbols come last.
	//declscope:private
	symtabAt int64
	//declscope:private
	stringsFrom int64
	//declscope:private
	signatureAt int64
	//declscope:private
	textFrom uint64
	//declscope:private
	textSize uint64
}

//declscope:shared // layout.go
func machORead(exe io.ReaderAt, size int64) (*machO, error) {
	bad := errors.New("a malformed executable for macOS")
	le := binary.LittleEndian
	var header [32]byte
	if _, err := exe.ReadAt(header[:], 0); err != nil {
		return nil, bad
	}
	commands := make([]byte, min(int64(le.Uint32(header[20:])), size-32))
	if _, err := exe.ReadAt(commands, 32); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	m := &machO{dataEnd: size}
	at := 0
	for range le.Uint32(header[16:]) {
		if at+8 > len(commands) {
			return nil, bad
		}
		c := commands[at:]
		length := int(le.Uint32(c[4:]))
		if length < 8 || length > len(c) {
			return nil, bad
		}
		c = c[:length]
		switch kind := le.Uint32(c); {
		case kind == 0x19 && length >= 72: // LC_SEGMENT_64
			switch name := string(c[8:24]); name {
			case "__LINKEDIT\x00\x00\x00\x00\x00\x00":
				m.linkeditAt = int64(32 + at)
				m.linkeditFrom = int64(le.Uint64(c[40:]))
			case "__TEXT\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00":
				m.textFrom, m.textSize = le.Uint64(c[40:]), le.Uint64(c[48:])
			}
		case kind == 0x2 && length >= 24: // LC_SYMTAB
			m.symtabAt = int64(32 + at)
			m.stringsFrom = int64(le.Uint32(c[16:]))
		case kind == 0x1d && length >= 16: // LC_CODE_SIGNATURE
			m.signatureAt = int64(32 + at)
			m.dataEnd = int64(le.Uint32(c[8:]))
		}
		at += length
	}
	if m.linkeditAt == 0 || m.linkeditFrom > m.dataEnd || m.dataEnd > size || m.stringsFrom > m.dataEnd {
		return nil, bad
	}
	return m, nil
}

// extend makes the headers of out cover its first end bytes, and signs it if
// the original was signed. macOS runs nothing unsigned on arm64.
//
// What was added counts as strings of the symbol table, since codesign
// refuses a file with bytes that belong to nothing.
//
//declscope:shared // app.go
func (m *machO) extend(out *os.File, end int64) error {
	const page = 16384
	le := binary.LittleEndian
	hashes := (end + machOPage - 1) / machOPage
	signature := int64(0)
	if m.signatureAt != 0 {
		signature = machOSignatureHead + hashes*sha256.Size
	}
	if end+signature > 1<<32-1 {
		return errors.New("macOS allows 4 GB for an executable")
	}
	put := func(at int64, b []byte) error {
		_, err := out.WriteAt(b, at)
		return err
	}
	size := uint64(end + signature - m.linkeditFrom)
	errs := []error{
		put(m.linkeditAt+32, le.AppendUint64(nil, (size+page-1)/page*page)),
		put(m.linkeditAt+48, le.AppendUint64(nil, size)),
	}
	if m.symtabAt != 0 {
		errs = append(errs, put(m.symtabAt+20, le.AppendUint32(nil, uint32(end-m.stringsFrom))))
	}
	if m.signatureAt == 0 {
		return errors.Join(errs...)
	}
	errs = append(errs, put(m.signatureAt+8, le.AppendUint32(le.AppendUint32(nil, uint32(end)), uint32(signature))))
	if err := errors.Join(errs...); err != nil {
		return err
	}
	// The hashes cover the headers too, so they come last.
	b, err := m.sign(out, end, hashes)
	if err != nil {
		return err
	}
	return put(end, b)
}

const (
	// machOPage is what one hash of a signature covers.
	machOPage = 4096
	// machOIdentifier names the program in the signature, as Go's linker does.
	machOIdentifier = "a.out\x00"
	// machOSignatureHead is the length of a signature before its hashes: the
	// blob that holds the parts, its one part, and the identifier.
	machOSignatureHead = 20 + 88 + int64(len(machOIdentifier))
)

// sign returns an ad-hoc signature of the first end bytes, as Go's linker
// makes: cs_blobs.h of XNU has the format, all in big-endian numbers.
func (m *machO) sign(out io.ReaderAt, end, hashes int64) ([]byte, error) {
	be := binary.BigEndian
	length := machOSignatureHead + hashes*sha256.Size
	b := make([]byte, 0, length)
	u32 := func(values ...uint32) {
		for _, v := range values {
			b = be.AppendUint32(b, v)
		}
	}
	// CSMAGIC_EMBEDDED_SIGNATURE, with one part: the code directory, at 20.
	u32(0xfade0cc0, uint32(length), 1, 0, 20)
	// CSMAGIC_CODEDIRECTORY, version 2.4, CS_ADHOC and CS_LINKER_SIGNED.
	u32(0xfade0c02, uint32(length-20), 0x20400, 0x20002)
	// The offsets of the hashes and of the identifier, no special hashes,
	// the number of hashes, and how much they cover.
	u32(uint32(machOSignatureHead-20), 88, 0, uint32(hashes), uint32(end))
	b = append(b, sha256.Size, 2, 0, 12) // SHA-256 of pages of 1<<12 bytes
	u32(0, 0, 0, 0)
	b = be.AppendUint64(b, 0)
	b = be.AppendUint64(b, m.textFrom)
	b = be.AppendUint64(b, m.textSize)
	b = be.AppendUint64(b, 1) // CS_EXECSEG_MAIN_BINARY
	b = append(b, machOIdentifier...)
	page := make([]byte, machOPage)
	r := io.NewSectionReader(out, 0, end)
	for range hashes {
		n, err := io.ReadFull(r, page)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		sum := sha256.Sum256(page[:n])
		b = append(b, sum[:]...)
	}
	return b, nil
}
