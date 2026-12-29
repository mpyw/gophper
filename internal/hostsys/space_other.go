//go:build !darwin && !dragonfly && !freebsd && !linux && !windows

//declscope:namespace system

package hostsys

import "errors"

func systemSpaceOf(string) (systemSpace, error) { return systemSpace{}, errors.ErrUnsupported }
