//declscope:namespace tty

package hosttty

import (
	"fmt"
	"os"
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
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		t.Fatal(err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		t.Fatal(err)
	}
	return user, ttyTestOpen(t, user, ttyTestName(unix.Minor(uint64(stat.Rdev))))
}

func ttyTestName(minor uint32) string {
	return fmt.Sprintf("/dev/ttys%03d", minor)
}
