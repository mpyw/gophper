//go:build !hostnet_portable

//declscope:namespace socket

package hostnet

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestSocketLinuxOptions(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestTCP)
	h.open(2, socketTestUDP)
	for _, tt := range []struct {
		name          string
		fd            int32
		level, opt, v int32
	}{
		{"TCP_DEFER_ACCEPT", 1, socketLevelTCP, 9, 3},
		{"TCP_CORK", 1, socketLevelTCP, 3, 1},
		{"TCP_USER_TIMEOUT", 1, socketLevelTCP, 18, 1234},
		{"SO_PRIORITY", 1, socketLevelSocket, 12, 5},
		{"IP_FREEBIND", 1, socketLevelIP, 15, 1},
		{"IP_MTU_DISCOVER", 2, socketLevelIP, 10, 2},
		{"IP_PKTINFO", 2, socketLevelIP, 8, 1},
		{"UDP_SEGMENT", 2, socketLevelUDP, 103, 1000},
	} {
		if errno := h.setoptInt(tt.fd, tt.level, tt.opt, tt.v); errno != 0 {
			t.Errorf("set %s = %d", tt.name, errno)
		}
		if v, errno := h.getoptInt(tt.fd, tt.level, tt.opt); errno != 0 || v != tt.v {
			t.Errorf("get %s = %d, errno %d, want %d", tt.name, v, errno, tt.v)
		}
	}
	if v, errno := h.getoptBytes(1, socketLevelTCP, 13); errno != 0 || len(v) < 2 || v[len(v)-1] != 0 {
		t.Errorf("TCP_CONGESTION = %q, %d", v, errno)
	}
	if errno := h.setoptBytes(1, socketLevelTCP, 13, []byte("reno")); errno != 0 {
		t.Errorf("set TCP_CONGESTION = %d", errno)
	}
	if errno := h.setoptBytes(1, socketLevelTCP, 13, []byte("no-such")); errno != wasi.ENOENT {
		t.Errorf("set an unknown TCP_CONGESTION = %d", errno)
	}
	rcvbuf, _ := h.getoptBytes(1, socketLevelSocket, socketOptRcvbuf)
	sndbuf, _ := h.getoptBytes(1, socketLevelSocket, socketOptSndbuf)
	if v, errno := h.getoptBytes(1, socketLevelSocket, 55); errno != 0 || len(v) != 36 || !bytes.Equal(v[4:8], rcvbuf) || !bytes.Equal(v[12:16], sndbuf) {
		t.Errorf("SO_MEMINFO = %v, %d", v, errno)
	}
	if errno := h.setoptInt(1, socketLevelSocket, 55, 1); errno != errnoENOPROTOOPT {
		t.Errorf("set SO_MEMINFO = %d", errno)
	}
	if _, errno := h.getoptBytes(1, socketLevelSocket, 51); errno != errnoENOPROTOOPT {
		t.Errorf("get SO_ATTACH_REUSEPORT_CBPF = %d", errno)
	}
}

// Every socket of a reuseport group is chosen by the program.
func TestSocketLinuxReuseportFilter(t *testing.T) {
	h := newSocketHarness(t)
	addr := "127.0.0.1:0"
	for fd := int32(1); fd <= 2; fd++ {
		h.open(fd, socketTestUDP)
		h.setoptInt(fd, socketLevelSocket, socketOptReuseport, 1)
		if errno := h.bind(fd, addr); errno != 0 {
			t.Fatalf("bind = %d", errno)
		}
		addr, _ = h.name(fd, 0, 64)
	}
	// BPF_RET | BPF_K, 1: always the second.
	ret := binary.LittleEndian.AppendUint32([]byte{0x06, 0, 0, 0}, 1)
	if errno := h.setoptBytes(1, socketLevelSocket, 51, ret); errno != 0 {
		t.Fatalf("SO_ATTACH_REUSEPORT_CBPF = %d", errno)
	}
	for _, bad := range [][]byte{nil, ret[:7]} {
		if errno := h.setoptBytes(1, socketLevelSocket, 51, bad); errno != wasi.EINVAL {
			t.Errorf("a program of %d bytes = %d", len(bad), errno)
		}
	}
	for range 8 {
		h.open(3, socketTestUDP)
		h.send(3, "x", addr, 0)
		if s, _, _ := h.recv(2, 1, 0); s != "x" {
			t.Errorf("recv = %q", s)
		}
		h.x.close(h.ctx, 3)
	}
}

func TestSocketLinuxBindToDevice(t *testing.T) {
	h := newSocketHarness(t)
	h.open(1, socketTestUDP)
	if errno := h.setoptBytes(1, socketLevelSocket, 25, []byte("lo")); errno != 0 {
		t.Skipf("SO_BINDTODEVICE = %d", errno)
	}
	if v, errno := h.getoptBytes(1, socketLevelSocket, 25); errno != 0 || strings.TrimRight(string(v), "\x00") != "lo" {
		t.Errorf("SO_BINDTODEVICE = %q, %d", v, errno)
	}
	if errno := h.setoptBytes(1, socketLevelSocket, 25, []byte("none")); errno != errnoENODEV {
		t.Errorf("an unknown device = %d, want ENODEV", errno)
	}
}

func TestSocketLinuxCredentials(t *testing.T) {
	h := newSocketHarness(t)
	h.pair(1, 2, socketTypeStream)
	want := []int32{int32(os.Getpid()), int32(os.Getuid()), int32(os.Getgid())}
	v, errno := h.getoptBytes(1, socketLevelSocket, 17)
	if errno != 0 || len(v) != 12 || int32(binary.LittleEndian.Uint32(v)) != want[0] {
		t.Errorf("SO_PEERCRED = %v, %d", v, errno)
	}
	if errno := h.setoptInt(2, socketLevelSocket, 16, 1); errno != 0 {
		t.Fatalf("SO_PASSCRED = %d", errno)
	}
	for _, ctl := range [][]byte{nil, socketControlBytes(socketLevelSocket, 2, want...)} {
		if n := h.sendmsg(1, "x", "", ctl, 0); n != 1 {
			t.Fatalf("sendmsg = %d", n)
		}
		m := socketControlInts(t, h.recvmsg(2, 1, 256, 0).control)
		if len(m) != 1 || len(m[0]) != 5 || m[0][1] != 2 || m[0][2] != want[0] || m[0][3] != want[1] || m[0][4] != want[2] {
			t.Errorf("control = %v, want %v", m, want)
		}
	}
}

// A ping of the host itself.
func TestSocketLinuxRaw(t *testing.T) {
	h := newSocketHarness(t)
	const icmp = 1
	if errno := h.x.open(h.ctx, 1, socketFamilyInet, socketTypeRaw, icmp); errno == wasi.EPERM {
		t.Skip("raw sockets need root")
	} else if errno != 0 {
		t.Fatalf("open = %d", errno)
	}
	for opt, want := range map[int32]int32{socketOptType: socketTypeRaw, socketOptProtocol: icmp} {
		if v, _ := h.getoptInt(1, socketLevelSocket, opt); v != want {
			t.Errorf("option %d = %d, want %d", opt, v, want)
		}
	}
	echo := []byte{8, 0, 0, 0, 0x12, 0x34, 0, 1}
	sum := uint32(0x0800 + 0x1234 + 0x0001)
	binary.BigEndian.PutUint16(echo[2:], ^uint16(sum))
	if n := h.send(1, string(echo), "127.0.0.1:0", 0); n != int32(len(echo)) {
		t.Fatalf("send = %d", n)
	}
	h.setoptBytes(1, socketLevelSocket, socketOptRcvtimeo, socketTimeval(socketLate))
	for {
		s, from, r := h.recv(1, 100, 0)
		if r < 28 || from != "127.0.0.1:0" {
			t.Fatalf("recv = %d from %q", r, from)
		}
		// After the IP header, the reply is type 0.
		if s[20] == 0 && s[24:26] == "\x12\x34" {
			break
		}
	}
}
