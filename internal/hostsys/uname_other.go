//go:build !unix

//declscope:namespace uname

package hostsys

func hostUname() (fields [4]string, ok bool) { return fields, false }
