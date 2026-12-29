//go:build unix

//declscope:namespace die

package main

import (
	"os"
	"strconv"
	"syscall"
)

// dieOf ends gophper by the signal that ended PHP, so that a parent process
// sees one, as from a native php. Go's runtime keeps handlers for most
// signals, and exec is what drops them all. It returns if that fails.
//
//declscope:shared // main.go
func dieOf(sig os.Signal) {
	n, ok := sig.(syscall.Signal)
	if !ok {
		return
	}
	// No core file: it would be the shell's.
	script := "ulimit -c 0; kill -" + strconv.Itoa(int(n)) + " $$"
	_ = syscall.Exec("/bin/sh", []string{"sh", "-c", script}, os.Environ()) // The exit code is left.
}
