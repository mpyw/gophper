//declscope:namespace system

package hostsys

import (
	"context"
	"io/fs"
	"os"

	"github.com/mpyw/gophper/internal/wasi"
)

// The file types of st_mode, as wasi-libc has them.
const (
	systemTypeFIFO      = 0o010000
	systemTypeChar      = 0o020000
	systemTypeDirectory = 0o040000
	systemTypeBlock     = 0o060000
	systemTypeRegular   = 0o100000
	systemTypeSocket    = 0o140000
)

// stdioFile returns the host's file behind a standard stream.
func (s *System) stdioFile(fd int32) (*os.File, bool) {
	if fd < 0 || int(fd) >= len(s.stdio) {
		return nil, false
	}
	f, ok := s.stdio[fd].(*os.File)
	return f, ok && f != nil
}

// stdioStat writes the stream's st_mode, uid and gid, and 1 if it can be
// read, each a u32. WASI has no type for a pipe.
func (x systemPathExports) stdioStat(ctx context.Context, m wasi.Module, fd int32, out uint32) int32 {
	f, ok := x.from(ctx).stdioFile(fd)
	if !ok {
		return wasi.EBADF
	}
	st, err := f.Stat()
	if err != nil {
		return systemErrno(err)
	}
	uid, gid := systemOwner(st)
	mem := m.Memory()
	mem.WriteUint32Le(out, systemFileType(st.Mode())|systemModeBits(st.Mode()))
	mem.WriteUint32Le(out+4, uid)
	mem.WriteUint32Le(out+8, gid)
	var reads uint32
	if systemReads(f, fd == 0) {
		reads = 1
	}
	mem.WriteUint32Le(out+12, reads)
	return 0
}

// stdioSeek moves the stream's offset, and writes the new one.
func (x systemPathExports) stdioSeek(ctx context.Context, m wasi.Module, fd int32, offset int64, whence int32, out uint32) int32 {
	f, ok := x.from(ctx).stdioFile(fd)
	if !ok {
		return wasi.ESPIPE
	}
	if whence < 0 || whence > 2 {
		return wasi.EINVAL
	}
	// Some hosts let a terminal or a pipe seek, to no effect.
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return wasi.ESPIPE
	}
	at, err := f.Seek(offset, int(whence))
	if err != nil {
		return wasi.EINVAL
	}
	mem := m.Memory()
	mem.WriteUint32Le(out, uint32(at))
	mem.WriteUint32Le(out+4, uint32(at>>32))
	return 0
}

func systemFileType(m fs.FileMode) uint32 {
	switch {
	case m.IsRegular():
		return systemTypeRegular
	case m.IsDir():
		return systemTypeDirectory
	case m&fs.ModeNamedPipe != 0:
		return systemTypeFIFO
	case m&fs.ModeSocket != 0:
		return systemTypeSocket
	case m&fs.ModeCharDevice != 0:
		return systemTypeChar
	case m&fs.ModeDevice != 0:
		return systemTypeBlock
	}
	return 0
}
