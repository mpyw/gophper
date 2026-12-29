//go:build (linux || darwin) && !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPTY(t *testing.T) {
	h := newSocketHarness(t)
	if errno := h.x.ptyOpen(h.ctx, 1, 2); errno != 0 {
		t.Fatalf("pty_open = %d", errno)
	}
	f, done, err := h.tab.ChildFile(2)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "test -t 0 && test -t 1 && echo terminal")
	cmd.Stdin, cmd.Stdout = f, f
	err = cmd.Run()
	done()
	if err != nil {
		t.Fatal(err)
	}
	master := h.tab.entries[1].file.fd
	poll := []unix.PollFd{{Fd: int32(master), Events: unix.POLLIN}}
	if n, err := unix.Poll(poll, 5000); n != 1 || err != nil {
		t.Fatalf("poll: %d, %v", n, err)
	}
	buf := make([]byte, 64)
	n, err := unix.Read(master, buf)
	// The terminal turns a newline into two characters.
	if got := string(buf[:max(n, 0)]); got != "terminal\r\n" || err != nil {
		t.Errorf("read %q, %v", got, err)
	}
	for _, fd := range []int32{1, 2} {
		if errno := h.x.close(h.ctx, fd); errno != 0 {
			t.Errorf("close %d = %d", fd, errno)
		}
	}
}
