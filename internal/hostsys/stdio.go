package hostsys

import (
	"context"
	"os"

	"github.com/mpyw/gophper/internal/wasi"
)

// stdioExports are the host functions for the standard streams.
//
//declscope:shared // system.go
type stdioExports struct {
	from func(context.Context) *System
}

// stdioFile returns the host's file behind a standard stream.
func (s *System) stdioFile(fd int32) (*os.File, bool) {
	if fd < 0 || int(fd) >= len(s.stdio) {
		return nil, false
	}
	f, ok := s.stdio[fd].(*os.File)
	return f, ok && f != nil
}

// stat writes the stream's st_mode, uid and gid, and 1 if it can be
// read, each a u32. WASI has no type for a pipe.
//
//declscope:shared // system.go
func (x stdioExports) stat(ctx context.Context, m wasi.Module, fd int32, out uint32) int32 {
	f, ok := x.from(ctx).stdioFile(fd)
	if !ok {
		return wasi.EBADF
	}
	st, err := f.Stat()
	if err != nil {
		return errnoFrom(err)
	}
	uid, gid := pathOwner(st)
	mem := m.Memory()
	mem.WriteUint32Le(out, modeTypeBits(st.Mode())|modeBits(st.Mode()))
	mem.WriteUint32Le(out+4, uid)
	mem.WriteUint32Le(out+8, gid)
	var reads uint32
	if stdioReads(f, fd == 0) {
		reads = 1
	}
	mem.WriteUint32Le(out+12, reads)
	return 0
}

// seek moves the stream's offset, and writes the new one.
//
//declscope:shared // system.go
func (x stdioExports) seek(ctx context.Context, m wasi.Module, fd int32, offset int64, whence int32, out uint32) int32 {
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
