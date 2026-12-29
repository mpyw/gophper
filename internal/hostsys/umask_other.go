//go:build !unix

//declscope:namespace umask

package hostsys

import "os"

// SystemUmask is what a Unix system starts with. This one has none.
var SystemUmask os.FileMode = 0o022
