//go:build !darwin && !linux && !windows

//declscope:namespace direct

package hostfs

import (
	"errors"
	"os"
)

// directNoFollow is no flag here.
const directNoFollow = 0 //declscope:shared(test) // hostfs_test.go

// directOpen and directStat leave everything to the os.Root.
func directOpen(*os.File, string, bool) (*os.File, error) { return nil, errors.ErrUnsupported }

func directStat(*os.File, string, bool) (os.FileInfo, error) { return nil, errors.ErrUnsupported }
