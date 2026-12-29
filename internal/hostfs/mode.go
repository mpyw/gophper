//declscope:namespace mode

package hostfs

import (
	"errors"
	"io/fs"
	"os"

	"github.com/mpyw/gophper-wasm/php/base"
)

// WithModes gives new files and directories of f the permissions that mode
// returns, if any. WASI creates them without. umask is the process's own,
// which the system takes off again.
func WithModes(f base.FS, umask os.FileMode, mode func() (os.FileMode, bool)) base.FS {
	return modeFS{FS: f, umask: umask, mode: mode}
}

type modeFS struct {
	base.FS
	umask os.FileMode
	mode  func() (os.FileMode, bool)
}

func (m modeFS) OpenFile(name string, flag int, perm os.FileMode) (base.File, error) {
	mode, ok := m.mode()
	if flag&os.O_CREATE == 0 || !ok {
		return m.FS.OpenFile(name, flag, perm)
	}
	if mode&m.umask == 0 {
		return m.FS.OpenFile(name, flag, mode)
	}
	// The umask would take bits away that the script wants. Only a file
	// that is new may get them, and O_EXCL tells.
	f, err := m.FS.OpenFile(name, flag|os.O_EXCL, mode)
	if err == nil {
		if err := f.Chmod(mode); err != nil {
			return nil, errors.Join(err, f.Close())
		}
		return f, nil
	}
	if flag&os.O_EXCL != 0 || !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return m.FS.OpenFile(name, flag, mode)
}

func (m modeFS) Mkdir(name string, perm os.FileMode) error {
	mode, ok := m.mode()
	if !ok {
		return m.FS.Mkdir(name, perm)
	}
	if err := m.FS.Mkdir(name, mode); err != nil {
		return err
	}
	// mkdir(2) takes no sticky bit on some systems.
	if mode&m.umask != 0 || mode&^os.ModePerm != 0 {
		return m.FS.Chmod(name, mode)
	}
	return nil
}
