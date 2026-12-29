package hostnet

import (
	"context"
	"encoding/binary"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/mpyw/gophper/internal/hostpath"
	"github.com/mpyw/gophper/internal/wasi"
)

// Sockets for PHP. gophper-wasm's compat/gophper_net.c routes every socket
// call on the guest side to the host functions here. See that file for why.
//
// The functions exist twice. socket_native.go makes the host's own system
// calls, on Linux, macOS and the BSDs. socket_portable.go builds on package
// net, for Windows and the rest. The build tag hostnet_portable selects the
// second one anywhere, to test it.

// The numbers of the ABI are Linux's, whatever the host is. Keep in sync
// with gophper-wasm (ABI.md).
const (
	socketFamilyUnix  int32 = 1
	socketFamilyInet  int32 = 2
	socketFamilyInet6 int32 = 10

	socketTypeStream    int32 = 1
	socketTypeDgram     int32 = 2
	socketTypeRaw       int32 = 3
	socketTypeRdm       int32 = 4
	socketTypeSeqpacket int32 = 5

	socketMsgOOB      int32 = 0x1
	socketMsgPeek     int32 = 0x2
	socketMsgCtrunc   int32 = 0x8
	socketMsgTrunc    int32 = 0x20
	socketMsgDontwait int32 = 0x40
	socketMsgWaitall  int32 = 0x100
	socketMsgErrqueue int32 = 0x2000

	socketPollIn  int32 = 1
	socketPollOut int32 = 2
	socketPollHup int32 = 4
	socketPollErr int32 = 8
	socketPollPri int32 = 16
	// socketPollFile marks a fd as a file of WASI's in the events of a poll.
	socketPollFile int32 = 32
)

// Option levels and names of the ABI.
const (
	socketLevelSocket int32 = 1
	socketLevelIP     int32 = 0
	socketLevelTCP    int32 = 6
	socketLevelUDP    int32 = 17
	socketLevelIPv6   int32 = 41

	socketOptDebug     int32 = 1
	socketOptReuseaddr int32 = 2
	socketOptType      int32 = 3
	socketOptError     int32 = 4
	socketOptDontroute int32 = 5
	socketOptBroadcast int32 = 6
	socketOptSndbuf    int32 = 7
	socketOptRcvbuf    int32 = 8
	socketOptKeepalive int32 = 9
	socketOptOobinline int32 = 10
	socketOptLinger    int32 = 13
	socketOptReuseport int32 = 15
	socketOptRcvlowat  int32 = 18
	socketOptSndlowat  int32 = 19
	socketOptRcvtimeo  int32 = 20
	socketOptSndtimeo  int32 = 21
	socketOptAccept    int32 = 30
	socketOptProtocol  int32 = 38
	socketOptDomain    int32 = 39

	socketOptNodelay int32 = 1 // of socketLevelTCP
)

// socketOptMax is the longest option value the guest may pass.
const socketOptMax = 4096

// ExportSockets adds the socket host functions to b, the "gophper" host
// module. from returns the sockets of the instance a call comes from.
func ExportSockets(b wasi.Exports, from func(context.Context) *Sockets) {
	x := socketExports{from: from}
	fns := map[string]any{
		"sock_open":      x.open,
		"sock_close":     x.close,
		"sock_connect":   x.connect,
		"sock_bind":      x.bind,
		"sock_listen":    x.listen,
		"sock_accept":    x.accept,
		"sock_recv":      x.recv,
		"sock_send":      x.send,
		"sock_shutdown":  x.shutdown,
		"sock_name":      x.name,
		"sock_getopt":    x.getopt,
		"sock_setopt":    x.setopt,
		"sock_poll":      x.poll,
		"sock_available": x.available,
		"pipe_open":      x.pipeOpen,
		"pty_open":       x.ptyOpen,
		"sock_pair":      x.pair,
		"sock_sendmsg":   x.sendmsg,
		"sock_recvmsg":   x.recvmsg,
		"sock_adopt":     x.adopt,
		"sock_atmark":    x.atmark,
		"net_interfaces": x.interfaces,
	}
	for name, fn := range fns {
		b[name] = fn
	}
}

// SocketPlaceholderDir is where SocketPlaceholderFS must be mounted.
// gophper-wasm's compat/gophper_net.c opens SocketPlaceholderDir/socket to reserve a
// WASI fd number for each socket.
const SocketPlaceholderDir = "/.gophper"

// SocketPlaceholderFS holds the empty file that reserves socket fds.
var SocketPlaceholderFS fs.FS = socketPlaceholderFS{}

type socketPlaceholderFS struct{}

func (socketPlaceholderFS) Open(name string) (fs.File, error) {
	switch name {
	case ".":
		return socketPlaceholderFile{dir: true}, nil
	case "socket":
		return socketPlaceholderFile{}, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// Sockets holds the sockets of one PHP instance, keyed by guest fd.
type Sockets struct {
	run wasi.Run
	// hostPath maps the path of a Unix socket to the host, as Options.HostPath
	// does for files. Nil maps none.
	hostPath SocketsHostPath
	// network lets PHP use TCP and UDP, and DNS through ExportDNS. Without
	// it, they fail with EACCES, as a firewall would make them.
	network bool
	// Descriptor returns the host descriptor behind a guest fd that is a
	// file, to pass it over a Unix socket. Nil passes none, and only this
	// instance can then take such an fd out of the socket again.
	Descriptor func(fd int32) (host uintptr, ok bool)
	// names maps the host paths of Unix sockets back to the paths PHP gave.
	// A mount can put a path elsewhere, as the server does with /tmp.
	namesMu sync.Mutex
	names   map[string]string
	entries map[int32]*socketEntry
	socketWaiters
}

// SocketsHostPath maps a path inside PHP to its host path, whether PHP may
// write there, and whether it maps at all.
type SocketsHostPath func(path string) (host string, writable, ok bool)

// NewSockets returns an empty table for one PHP instance. A Unix socket's
// path goes through hostPath, as a file's does: a sandbox reaches no host
// socket, such as Docker's.
func NewSockets(run wasi.Run, hostPath SocketsHostPath, network bool) *Sockets {
	return &Sockets{run: run, hostPath: hostPath, network: network, entries: map[int32]*socketEntry{}, socketWaiters: newSocketWaiters()}
}

// Network reports whether PHP may use TCP, UDP and DNS.
func (t *Sockets) Network() bool { return t.network }

// Run is the run the sockets belong to.
func (t *Sockets) Run() wasi.Run { return t.run }

// unixHost maps the path of a Unix socket. bind creates the file, so it
// needs a writable path. A relative one follows its directory and a NUL.
func (t *Sockets) unixHost(path string, create bool) (string, int32) {
	if t.hostPath == nil {
		return "", wasi.ENOENT
	}
	name := path
	if dir, rel, relative := strings.Cut(path, "\x00"); relative {
		name, path = rel, strings.TrimSuffix(dir, "/")+"/"+rel
	}
	host, writable, ok := t.hostPath(path)
	switch {
	case !ok:
		return "", wasi.ENOENT
	case create && !writable:
		return "", wasi.EROFS
	}
	t.namesMu.Lock()
	defer t.namesMu.Unlock()
	// A worker lives through many scripts. Forgetting old names only
	// makes them look as the default mapping would.
	if t.names == nil || len(t.names) >= 1024 {
		t.names = map[string]string{}
	}
	// The name of a socket is the one it was bound to, whatever name
	// others connect to.
	if _, known := t.names[host]; create || !known {
		t.names[host] = name
	}
	return host, 0
}

// guestPath is the path PHP gave for the Unix socket at host, or else the
// one the default mapping would give.
func (t *Sockets) guestPath(host string) string {
	t.namesMu.Lock()
	defer t.namesMu.Unlock()
	if guest, ok := t.names[host]; ok {
		return guest
	}
	return hostpath.Guest(host)
}

// socketExports are the host functions. Each returns a WASI errno, or for
// the int32 counts, -errno.
type socketExports struct {
	from func(context.Context) *Sockets
}

func socketString(m wasi.Module, ptr, n uint32) string {
	b, _ := m.Memory().Read(ptr, n)
	return string(b)
}

func socketWriteText(m wasi.Module, text string, ptr, capacity, lenPtr uint32) {
	if lenPtr == 0 {
		return
	}
	if len(text) > int(capacity) {
		text = text[:capacity]
	}
	m.Memory().WriteString(ptr, text)
	m.Memory().WriteUint32Le(lenPtr, uint32(len(text)))
}

// socketWriteValue writes an option's value, cut to capacity, and its length.
func socketWriteValue(m wasi.Module, v []byte, ptr, capacity, lenPtr uint32) int32 {
	v = v[:min(len(v), int(capacity))]
	if !m.Memory().Write(ptr, v) || !m.Memory().WriteUint32Le(lenPtr, uint32(len(v))) {
		return errnoEFAULT
	}
	return 0
}

// socketInt is an int option's value. A one-byte value is an int too, as
// for IP_MULTICAST_TTL.
func socketInt(v []byte) (int32, bool) {
	switch {
	case len(v) >= 4:
		return int32(binary.LittleEndian.Uint32(v)), true
	case len(v) == 1:
		return int32(v[0]), true
	}
	return 0, false
}

func socketIntValue(v int32) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) }

// socketPlaceholderFile is the empty file, or the directory holding it.
type socketPlaceholderFile struct{ dir bool }

func (f socketPlaceholderFile) Stat() (fs.FileInfo, error) { return f, nil }
func (socketPlaceholderFile) Read([]byte) (int, error)     { return 0, io.EOF }
func (socketPlaceholderFile) Close() error                 { return nil }
func (socketPlaceholderFile) ReadDir(int) ([]fs.DirEntry, error) {
	return nil, nil
}

func (f socketPlaceholderFile) Name() string {
	if f.dir {
		return "."
	}
	return "socket"
}
func (socketPlaceholderFile) Size() int64 { return 0 }
func (f socketPlaceholderFile) Mode() fs.FileMode {
	if f.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (socketPlaceholderFile) ModTime() time.Time { return time.Time{} }
func (f socketPlaceholderFile) IsDir() bool      { return f.dir }
func (socketPlaceholderFile) Sys() any           { return nil }
