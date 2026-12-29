//declscope:namespace space

package hostsys

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

//declscope:shared // path.go
func diskSpaceOf(path string) (diskSpace, error) {
	st, err := os.Stat(path)
	if err != nil {
		return diskSpace{}, err
	}
	if !st.IsDir() {
		path = filepath.Dir(path)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return diskSpace{}, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(name, &available, &total, &free); err != nil {
		return diskSpace{}, err
	}
	return diskSpace{1, total, free, available}, nil
}
