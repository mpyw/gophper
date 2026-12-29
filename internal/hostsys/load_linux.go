//declscope:namespace load

package hostsys

import (
	"fmt"
	"os"
)

func loadRead() (avg [3]float64, err error) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return avg, err
	}
	_, err = fmt.Sscan(string(b), &avg[0], &avg[1], &avg[2])
	return avg, err
}
