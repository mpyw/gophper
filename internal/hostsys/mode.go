package hostsys

import "io/fs"

// The file types of st_mode, as wasi-libc has them.
const (
	//declscope:shared(test) // path_test.go, stdio_test.go
	modeTypeFIFO = 0o010000
	modeTypeChar = 0o020000
	//declscope:shared(test) // path_test.go
	modeTypeDirectory = 0o040000
	modeTypeBlock     = 0o060000
	//declscope:shared(test) // path_test.go, stdio_test.go
	modeTypeRegular = 0o100000
	modeTypeSocket  = 0o140000
)

// modeFromBits converts the permission bits of st_mode to a FileMode.
//
//declscope:shared // path.go, system.go
func modeFromBits(bits int32) fs.FileMode {
	fm := fs.FileMode(bits) & fs.ModePerm
	if bits&0o4000 != 0 {
		fm |= fs.ModeSetuid
	}
	if bits&0o2000 != 0 {
		fm |= fs.ModeSetgid
	}
	if bits&0o1000 != 0 {
		fm |= fs.ModeSticky
	}
	return fm
}

// modeBits converts a FileMode to the permission bits of st_mode.
//
//declscope:shared // path.go, stdio.go, system.go
func modeBits(m fs.FileMode) uint32 {
	bits := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

// modeTypeBits returns the bits of st_mode for the type of a file.
//
//declscope:shared // path.go, stdio.go
func modeTypeBits(m fs.FileMode) uint32 {
	switch {
	case m.IsRegular():
		return modeTypeRegular
	case m.IsDir():
		return modeTypeDirectory
	case m&fs.ModeNamedPipe != 0:
		return modeTypeFIFO
	case m&fs.ModeSocket != 0:
		return modeTypeSocket
	case m&fs.ModeCharDevice != 0:
		return modeTypeChar
	case m&fs.ModeDevice != 0:
		return modeTypeBlock
	}
	return 0
}
