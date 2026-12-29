//go:build darwin || dragonfly || freebsd || linux

//declscope:namespace system

package hostsys

import "golang.org/x/sys/unix"

func systemSpaceOf(path string) (systemSpace, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return systemSpace{}, err
	}
	// FreeBSD counts what root has left for itself as less than nothing.
	available := max(int64(st.Bavail), 0)
	return systemSpace{uint64(st.Bsize), st.Blocks, st.Bfree, uint64(available)}, nil
}
