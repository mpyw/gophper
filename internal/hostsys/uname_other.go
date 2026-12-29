//go:build !unix

//declscope:namespace system

package hostsys

func systemHostUname() (fields [4]string, ok bool) { return fields, false }
