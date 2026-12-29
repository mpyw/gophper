//declscope:namespace usage

package hostsys

import "golang.org/x/sys/windows"

// hostUsage has the times of the process. Windows keeps none for
// children.
func hostUsage(children bool) (usageFields, error) {
	if children {
		return usageFields{}, nil
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		return usageFields{}, err
	}
	// Durations here, in units of 100 ns. Filetime.Nanoseconds is for dates.
	micros := func(t windows.Filetime) int64 {
		return (int64(t.HighDateTime)<<32 | int64(t.LowDateTime)) / 10
	}
	return usageFields{micros(user), micros(kernel)}, nil
}
