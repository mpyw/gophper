package gophper

import (
	"io/fs"
	"slices"

	"github.com/mpyw/gophper/internal/hostfs"
)

// FSConfig is the file system PHP sees: directories of the host and io/fs
// file systems, each at a path. The zero value has none. Each method returns
// a new FSConfig, and a later mount hides an earlier one at the same path.
type FSConfig struct {
	mounts []hostfs.Mount //declscope:shared // engine.go opens them for each run
}

// NewFSConfig returns an empty file system.
func NewFSConfig() FSConfig { return FSConfig{} }

func (c FSConfig) with(m hostfs.Mount) FSConfig {
	return FSConfig{mounts: append(slices.Clip(c.mounts), m)}
}

// WithDirMount mounts the host directory dir at guestPath.
func (c FSConfig) WithDirMount(dir, guestPath string) FSConfig {
	return c.with(hostfs.Dir(dir, guestPath, false))
}

// WithReadOnlyDirMount mounts the host directory dir at guestPath. PHP
// cannot change what is in it.
func (c FSConfig) WithReadOnlyDirMount(dir, guestPath string) FSConfig {
	return c.with(hostfs.Dir(dir, guestPath, true))
}

// WithFSMount mounts f at guestPath. PHP cannot change what is in it.
func (c FSConfig) WithFSMount(f fs.FS, guestPath string) FSConfig {
	return c.with(hostfs.FS(f, guestPath))
}
