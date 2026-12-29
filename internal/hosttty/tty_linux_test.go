//declscope:namespace tty

package hosttty

import (
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

// ttyTestTerminal returns both sides of a new terminal: the one of the user, and
// the one of the program.
func ttyTestTerminal(t *testing.T) (user, program *os.File) {
	t.Helper()
	user, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no terminals here: ", err)
	}
	fd := int(user.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	return user, ttyTestOpen(t, user, "/dev/pts/"+strconv.Itoa(n))
}
