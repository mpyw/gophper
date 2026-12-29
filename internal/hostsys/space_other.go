//go:build !darwin && !dragonfly && !freebsd && !linux && !windows

//declscope:namespace space

package hostsys

import "errors"

func diskSpaceOf(string) (diskSpace, error) { return diskSpace{}, errors.ErrUnsupported }
