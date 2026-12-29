//go:build !unix

//declscope:namespace die

package main

import "os"

// dieOf does nothing: only Unix processes end by a signal.
//
//declscope:shared // main.go
func dieOf(os.Signal) {}
