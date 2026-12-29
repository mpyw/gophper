//declscope:namespace direct

package hostfs

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	"golang.org/x/sys/windows"
)

// directNoFollow is no flag here.
const directNoFollow = 0 //declscope:shared(test) // hostfs_test.go

// directOpen opens the file name below dir. A symbolic link or a junction
// anywhere in name is an error, and so is a directory.
func directOpen(dir *os.File, name string, _ bool) (*os.File, error) {
	return directOpenAt(dir, name, windows.FILE_GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE)
}

func directStat(dir *os.File, name string, _ bool) (st os.FileInfo, err error) {
	f, err := directOpenAt(dir, name, windows.FILE_READ_ATTRIBUTES, 0)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return f.Stat()
}

// directOpenAt opens name as os.Root opens each part of a path. That NT
// call takes a path of several parts too, and refuses the links in it.
func directOpenAt(dir *os.File, name string, access, options uint32) (*os.File, error) {
	// No "..", drive, stream or device name.
	if !filepath.IsLocal(name) {
		return nil, errors.ErrUnsupported
	}
	name = filepath.FromSlash(name)
	at := &windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	at.Length = uint32(reflect.TypeOf(*at).Size())
	if name != "." { // dir itself has no name
		var err error
		if at.ObjectName, err = windows.NewNTUnicodeString(name); err != nil {
			return nil, err
		}
	}
	var h windows.Handle
	err := windows.NtCreateFile(&h, access|windows.SYNCHRONIZE|windows.STANDARD_RIGHTS_READ|windows.FILE_READ_ATTRIBUTES|windows.FILE_READ_EA,
		at, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_FOR_BACKUP_INTENT|options, 0, 0)
	runtime.KeepAlive(dir)
	if status, ok := errors.AsType[windows.NTStatus](err); ok {
		return nil, status.Errno()
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), filepath.Join(dir.Name(), name)), nil
}
