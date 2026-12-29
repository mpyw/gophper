//go:build !unix && !windows

//declscope:namespace lock

package hostsys

import (
	"errors"
	"os"
)

// errLockBusy is the error of a non-blocking attempt on a held lock.
var errLockBusy = errors.New("hostsys: the file is locked")

// lockFile fails: this host has no file locks gophper knows of. A
// lock that succeeded without excluding anyone would let two writers in.
func lockFile(*os.File, int32) error { return errors.ErrUnsupported }

// lockHostDescriptor is lockFile for a descriptor.
func lockHostDescriptor(uintptr, int32) error { return errors.ErrUnsupported }
