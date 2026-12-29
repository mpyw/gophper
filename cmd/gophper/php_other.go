//go:build !unix

//declscope:namespace php

package main

import "os"

// phpSignals are the signals "gophper php" passes to PHP.
var phpSignals = []os.Signal{os.Interrupt}
