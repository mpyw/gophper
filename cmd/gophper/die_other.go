//go:build !unix

//declscope:namespace main

package main

import "os"

// dieOf does nothing: only Unix processes end by a signal.
func dieOf(os.Signal) {}
