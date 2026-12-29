//go:build !unix

//declscope:namespace stdio

package hostsys

import "os"

// stdioReads tells whether f was opened for reading. Go does not tell, so it
// is what the stream is for.
func stdioReads(_ *os.File, input bool) bool { return input }
