//go:build !unix && !windows

//declscope:namespace usage

package hostsys

func hostUsage(bool) (usageFields, error) { return usageFields{}, nil }
