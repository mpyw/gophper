//go:build darwin || dragonfly || freebsd || linux

//declscope:namespace space

package hostsys

import "golang.org/x/sys/unix"

//declscope:shared // path.go
func diskSpaceOf(path string) (diskSpace, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return diskSpace{}, err
	}
	// FreeBSD counts what root has left for itself as less than nothing.
	available := max(int64(st.Bavail), 0)
	return diskSpace{uint64(st.Bsize), st.Blocks, st.Bfree, uint64(available)}, nil
}
