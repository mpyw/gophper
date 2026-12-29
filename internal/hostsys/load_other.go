//go:build !linux && !darwin

//declscope:namespace load

package hostsys

import "errors"

func loadRead() (avg [3]float64, err error) {
	return avg, errors.ErrUnsupported
}
