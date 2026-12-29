//go:build !unix

//declscope:namespace system

package hostsys

import (
	"errors"
	"io/fs"
	"os"
)

// systemOwner reports every file as the current user's, with the uid and
// gid userCurrentIDs gives: the host has no uids.
func systemOwner(fs.FileInfo) (uint32, uint32) {
	uid, gid, _ := userCurrentIDs()
	return uid, gid
}

// systemBlocks works out the blocks from the size: Go does not tell more.
func systemBlocks(st fs.FileInfo) (size uint32, blocks uint64) {
	if n := st.Size(); n > 0 {
		blocks = (uint64(n) + 511) / 512
	}
	return systemBlockSize, blocks
}

func systemMkfifo(string, uint32) error { return errors.ErrUnsupported }

// systemReads tells whether f was opened for reading. Go does not tell, so it
// is what the stream is for.
func systemReads(_ *os.File, input bool) bool { return input }

// systemAccess checks that the file exists, and for writing, that it is not
// read-only. Windows ignores that attribute on a directory, and has no other
// permissions that Go reports.
func systemAccess(path string, mode int32) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if mode&systemAccessWrite != 0 && !fi.IsDir() && fi.Mode().Perm()&0o200 == 0 {
		return fs.ErrPermission
	}
	return nil
}
