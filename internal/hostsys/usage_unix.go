//go:build unix

//declscope:namespace system

package hostsys

import "golang.org/x/sys/unix"

func systemHostUsage(children bool) (systemUsageFields, error) {
	who := unix.RUSAGE_SELF
	if children {
		who = unix.RUSAGE_CHILDREN
	}
	var u unix.Rusage
	if err := unix.Getrusage(who, &u); err != nil {
		return systemUsageFields{}, err
	}
	// The widths of the fields differ between systems.
	return systemUsageFields{
		u.Utime.Nano() / 1000, u.Stime.Nano() / 1000,
		int64(u.Maxrss), int64(u.Ixrss), int64(u.Idrss), int64(u.Isrss),
		int64(u.Minflt), int64(u.Majflt), int64(u.Nswap),
		int64(u.Inblock), int64(u.Oublock), int64(u.Msgsnd), int64(u.Msgrcv),
		int64(u.Nsignals), int64(u.Nvcsw), int64(u.Nivcsw),
	}, nil
}
