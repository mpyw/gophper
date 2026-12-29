//declscope:namespace system

package hostsys

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func systemSpaceOf(path string) (systemSpace, error) {
	st, err := os.Stat(path)
	if err != nil {
		return systemSpace{}, err
	}
	if !st.IsDir() {
		path = filepath.Dir(path)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return systemSpace{}, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(name, &available, &total, &free); err != nil {
		return systemSpace{}, err
	}
	return systemSpace{1, total, free, available}, nil
}
