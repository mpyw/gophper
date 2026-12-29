//declscope:namespace system

package hostsys

import "golang.org/x/sys/windows"

// systemHostUsage has the times of the process. Windows keeps none for
// children.
func systemHostUsage(children bool) (systemUsageFields, error) {
	if children {
		return systemUsageFields{}, nil
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		return systemUsageFields{}, err
	}
	// Durations here, in units of 100 ns. Filetime.Nanoseconds is for dates.
	micros := func(t windows.Filetime) int64 {
		return (int64(t.HighDateTime)<<32 | int64(t.LowDateTime)) / 10
	}
	return systemUsageFields{micros(user), micros(kernel)}, nil
}
