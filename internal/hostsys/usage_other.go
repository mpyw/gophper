//go:build !unix && !windows

//declscope:namespace system

package hostsys

func systemHostUsage(bool) (systemUsageFields, error) { return systemUsageFields{}, nil }
