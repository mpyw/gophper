//go:build !unix

//declscope:namespace path

package hostsys

import (
	"errors"
	"io/fs"
	"os"
)

// pathOwner reports every file as the current user's, with the uid and
// gid userCurrentIDs gives: the host has no uids.
//
//declscope:shared // stdio.go
func pathOwner(fs.FileInfo) (uint32, uint32) {
	uid, gid, _ := userCurrentIDs()
	return uid, gid
}

// pathBlocks works out the blocks from the size: Go does not tell more.
func pathBlocks(st fs.FileInfo) (size uint32, blocks uint64) {
	if n := st.Size(); n > 0 {
		blocks = (uint64(n) + 511) / 512
	}
	return pathBlockSize, blocks
}

func pathMkfifo(string, uint32) error { return errors.ErrUnsupported }

// pathAccess checks that the file exists, and for writing, that it is not
// read-only. Windows ignores that attribute on a directory, and has no other
// permissions that Go reports.
func pathAccess(path string, mode int32) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if mode&pathAccessWrite != 0 && !fi.IsDir() && fi.Mode().Perm()&0o200 == 0 {
		return fs.ErrPermission
	}
	return nil
}
