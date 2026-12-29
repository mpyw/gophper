package hostnet

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"

	"github.com/mpyw/gophper/internal/wasi"
)

// The errnos that package wasi does not name, as wasi-libc numbers them.
//
//declscope:shared // what the socket files return
const (
	errnoEBUSY        int32 = 10
	errnoEDOM         int32 = 18
	errnoEEXIST       int32 = 20
	errnoEFAULT       int32 = 21
	errnoEISDIR       int32 = 31
	errnoELOOP        int32 = 32
	errnoEMFILE       int32 = 33
	errnoENAMETOOLONG int32 = 37
	errnoENETDOWN     int32 = 38
	errnoENETRESET    int32 = 39
	errnoENFILE       int32 = 41
	errnoENOBUFS      int32 = 42
	errnoENODEV       int32 = 43
	errnoENOMEM       int32 = 48
	errnoENOPROTOOPT  int32 = 50
	errnoENOSPC       int32 = 51
	errnoENOTDIR      int32 = 54
	errnoENOTSOCK     int32 = 57
	errnoENXIO        int32 = 60
	errnoEPROTO       int32 = 65
	errnoEPROTOTYPE   int32 = 67
	errnoERANGE       int32 = 68
)

// errnoFrom maps a Go network error to the WASI errno a POSIX call would set.
//
//declscope:shared // every socket file
func errnoFrom(err error) int32 {
	for _, table := range [][]errnoMapping{errnoBySyscall, errnoByPlatform} {
		for _, m := range table {
			if errors.Is(err, m.sys) {
				return m.wasi
			}
		}
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, os.ErrDeadlineExceeded):
		return wasi.ETIMEDOUT
	case errors.Is(err, net.ErrClosed):
		return wasi.EBADF
	case errors.Is(err, context.Canceled):
		return wasi.EINTR
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return wasi.EHOSTUNREACH
	}
	return wasi.EIO
}

// errnoMapping pairs a host error number with the WASI errno it means.
type errnoMapping struct {
	sys  syscall.Errno
	wasi int32
}

var errnoBySyscall = []errnoMapping{
	{syscall.ECONNREFUSED, wasi.ECONNREFUSED},
	{syscall.ECONNRESET, wasi.ECONNRESET},
	{syscall.ECONNABORTED, wasi.ECONNABORTED},
	{syscall.ETIMEDOUT, wasi.ETIMEDOUT},
	{syscall.EHOSTUNREACH, wasi.EHOSTUNREACH},
	{syscall.ENETUNREACH, wasi.ENETUNREACH},
	{syscall.EADDRINUSE, wasi.EADDRINUSE},
	{syscall.EADDRNOTAVAIL, wasi.EADDRNOTAVAIL},
	{syscall.EACCES, wasi.EACCES},
	{syscall.EPERM, wasi.EPERM},
	{syscall.EPIPE, wasi.EPIPE},
	{syscall.ENOENT, wasi.ENOENT},
	{syscall.EAFNOSUPPORT, wasi.EAFNOSUPPORT},
	{syscall.EINVAL, wasi.EINVAL},
	{syscall.EMSGSIZE, wasi.EMSGSIZE},
	{syscall.ENOTCONN, wasi.ENOTCONN},
	{syscall.EISCONN, wasi.EISCONN},
	{syscall.EAGAIN, wasi.EAGAIN},
	{syscall.EALREADY, wasi.EALREADY},
	{syscall.EINPROGRESS, wasi.EINPROGRESS},
	{syscall.EINTR, wasi.EINTR},
	{syscall.EBADF, wasi.EBADF},
	{syscall.EDESTADDRREQ, wasi.EDESTADDRREQ},
	{syscall.EOPNOTSUPP, wasi.ENOTSUP},
	{syscall.ENOTSUP, wasi.ENOTSUP},
	{syscall.EPFNOSUPPORT, wasi.EAFNOSUPPORT},
	{syscall.EPROTONOSUPPORT, wasi.EPROTONOSUPPORT},
	{syscall.ESOCKTNOSUPPORT, wasi.EPROTONOSUPPORT}, // WASI has none of its own
	{syscall.EHOSTDOWN, wasi.EHOSTUNREACH},          // likewise
	{syscall.ESHUTDOWN, wasi.EPIPE},                 // likewise
	{syscall.EROFS, wasi.EROFS},
	{syscall.EBUSY, errnoEBUSY},
	{syscall.EDOM, errnoEDOM},
	{syscall.EEXIST, errnoEEXIST},
	{syscall.EFAULT, errnoEFAULT},
	{syscall.EISDIR, errnoEISDIR},
	{syscall.ELOOP, errnoELOOP},
	{syscall.EMFILE, errnoEMFILE},
	{syscall.ENAMETOOLONG, errnoENAMETOOLONG},
	{syscall.ENETDOWN, errnoENETDOWN},
	{syscall.ENETRESET, errnoENETRESET},
	{syscall.ENFILE, errnoENFILE},
	{syscall.ENOBUFS, errnoENOBUFS},
	{syscall.ENODEV, errnoENODEV},
	{syscall.ENOMEM, errnoENOMEM},
	{syscall.ENOPROTOOPT, errnoENOPROTOOPT},
	{syscall.ENOSPC, errnoENOSPC},
	{syscall.ENOTDIR, errnoENOTDIR},
	{syscall.ENOTSOCK, errnoENOTSOCK},
	{syscall.ENXIO, errnoENXIO},
	{syscall.EPROTO, errnoEPROTO},
	{syscall.EPROTOTYPE, errnoEPROTOTYPE},
	{syscall.ERANGE, errnoERANGE},
}
