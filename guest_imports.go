//declscope:namespace guest

package gophper

import (
	"context"

	"github.com/mpyw/gophper-wasm/php/base"

	"github.com/mpyw/gophper/internal/wasi"
)

// guestCalls are the host functions PHP imports, one for each.
type guestCalls struct {
	setTimeout   func(context.Context, int32)
	yield        func(context.Context)
	sockOpen     func(context.Context, int32, int32) int32
	sockPair     func(context.Context, int32, int32) int32
	sockConnect  func(context.Context, wasi.Module, int32, uint32, uint32, int32) int32
	sockBind     func(context.Context, wasi.Module, int32, uint32, uint32) int32
	sockListen   func(context.Context, int32, int32) int32
	sockAccept   func(context.Context, int32, int32, int32) int32
	sockName     func(context.Context, wasi.Module, int32, int32, uint32, uint32, uint32) int32
	sockGetopt   func(context.Context, wasi.Module, int32, int32, uint32) int32
	sockSetopt   func(context.Context, int32, int32, int32) int32
	sockRecv     func(context.Context, wasi.Module, int32, uint32, int32, int32, uint32, uint32, uint32) int32
	sockSend     func(context.Context, wasi.Module, int32, uint32, int32, int32, uint32, uint32) int32
	sockShutdown func(context.Context, int32, int32) int32
	sockClose    func(context.Context, int32) int32
	sockPoll     func(context.Context, wasi.Module, uint32, uint32, uint32, int32, int32) int32
	dnsLookup    func(context.Context, wasi.Module, uint32, uint32, int32, uint32, uint32) int32
	dnsReverse   func(context.Context, wasi.Module, uint32, uint32, uint32, uint32) int32
	pipeOpen     func(context.Context, int32, int32) int32
	procSpawn    func(context.Context, wasi.Module, uint32, uint32, int32, uint32, uint32, uint32, uint32, uint32, uint32, uint32, int32, uint32) int32
	procWait     func(context.Context, wasi.Module, int32, int32, uint32) int32
	procKill     func(context.Context, int32, int32) int32
	userIds      func(context.Context, wasi.Module, uint32, int32) int32
	userGet      func(context.Context, wasi.Module, int32, int32, uint32, uint32, uint32, int32) int32
	fileLock     func(context.Context, wasi.Module, int32, uint32, uint32, int32) int32
	fileUnlock   func(context.Context, int32) int32
	hostName     func(context.Context, wasi.Module, uint32, int32) int32
	pathStat     func(context.Context, wasi.Module, uint32, uint32, int32, uint32) int32
	pathAccess   func(context.Context, wasi.Module, uint32, uint32, int32) int32
	pathChmod    func(context.Context, wasi.Module, uint32, uint32, int32) int32
	pathChown    func(context.Context, wasi.Module, uint32, uint32, int32, int32, int32) int32
	dnsQuery     func(context.Context, wasi.Module, uint32, uint32, int32, int32, uint32, uint32) int32
	sigTake      func(context.Context) int64
	sigWatch     func(context.Context, int64, int64)
	sigWait      func(context.Context, int64, int32) int32
	alarm        func(context.Context, int32) int32
	extDefs      func(context.Context, wasi.Module, uint32, int32) int32
	extProblem   func(context.Context, wasi.Module, uint32, int32)
	fnRequest    func(context.Context, int32)
	fnCall       func(context.Context, wasi.Module, int32, int32, uint32, int32) int32
	fnResume     func(context.Context, wasi.Module, int32, uint32, int32) int32
	fnTake       func(context.Context, wasi.Module, uint32, int32) int32
	objRelease   func(context.Context, int64)
	fnCollect    func(context.Context) int32
}

// newGuestCalls takes them from what the host packages export.
func newGuestCalls(x wasi.Exports) *guestCalls {
	return &guestCalls{
		setTimeout:   guestCall[func(context.Context, int32)](x, "set_timeout"),
		yield:        guestCall[func(context.Context)](x, "yield"),
		sockOpen:     guestCall[func(context.Context, int32, int32) int32](x, "sock_open"),
		sockPair:     guestCall[func(context.Context, int32, int32) int32](x, "sock_pair"),
		sockConnect:  guestCall[func(context.Context, wasi.Module, int32, uint32, uint32, int32) int32](x, "sock_connect"),
		sockBind:     guestCall[func(context.Context, wasi.Module, int32, uint32, uint32) int32](x, "sock_bind"),
		sockListen:   guestCall[func(context.Context, int32, int32) int32](x, "sock_listen"),
		sockAccept:   guestCall[func(context.Context, int32, int32, int32) int32](x, "sock_accept"),
		sockName:     guestCall[func(context.Context, wasi.Module, int32, int32, uint32, uint32, uint32) int32](x, "sock_name"),
		sockGetopt:   guestCall[func(context.Context, wasi.Module, int32, int32, uint32) int32](x, "sock_getopt"),
		sockSetopt:   guestCall[func(context.Context, int32, int32, int32) int32](x, "sock_setopt"),
		sockRecv:     guestCall[func(context.Context, wasi.Module, int32, uint32, int32, int32, uint32, uint32, uint32) int32](x, "sock_recv"),
		sockSend:     guestCall[func(context.Context, wasi.Module, int32, uint32, int32, int32, uint32, uint32) int32](x, "sock_send"),
		sockShutdown: guestCall[func(context.Context, int32, int32) int32](x, "sock_shutdown"),
		sockClose:    guestCall[func(context.Context, int32) int32](x, "sock_close"),
		sockPoll:     guestCall[func(context.Context, wasi.Module, uint32, uint32, uint32, int32, int32) int32](x, "sock_poll"),
		dnsLookup:    guestCall[func(context.Context, wasi.Module, uint32, uint32, int32, uint32, uint32) int32](x, "dns_lookup"),
		dnsReverse:   guestCall[func(context.Context, wasi.Module, uint32, uint32, uint32, uint32) int32](x, "dns_reverse"),
		pipeOpen:     guestCall[func(context.Context, int32, int32) int32](x, "pipe_open"),
		procSpawn:    guestCall[func(context.Context, wasi.Module, uint32, uint32, int32, uint32, uint32, uint32, uint32, uint32, uint32, uint32, int32, uint32) int32](x, "proc_spawn"),
		procWait:     guestCall[func(context.Context, wasi.Module, int32, int32, uint32) int32](x, "proc_wait"),
		procKill:     guestCall[func(context.Context, int32, int32) int32](x, "proc_kill"),
		userIds:      guestCall[func(context.Context, wasi.Module, uint32, int32) int32](x, "user_ids"),
		userGet:      guestCall[func(context.Context, wasi.Module, int32, int32, uint32, uint32, uint32, int32) int32](x, "user_get"),
		fileLock:     guestCall[func(context.Context, wasi.Module, int32, uint32, uint32, int32) int32](x, "file_lock"),
		fileUnlock:   guestCall[func(context.Context, int32) int32](x, "file_unlock"),
		hostName:     guestCall[func(context.Context, wasi.Module, uint32, int32) int32](x, "host_name"),
		pathStat:     guestCall[func(context.Context, wasi.Module, uint32, uint32, int32, uint32) int32](x, "path_stat"),
		pathAccess:   guestCall[func(context.Context, wasi.Module, uint32, uint32, int32) int32](x, "path_access"),
		pathChmod:    guestCall[func(context.Context, wasi.Module, uint32, uint32, int32) int32](x, "path_chmod"),
		pathChown:    guestCall[func(context.Context, wasi.Module, uint32, uint32, int32, int32, int32) int32](x, "path_chown"),
		dnsQuery:     guestCall[func(context.Context, wasi.Module, uint32, uint32, int32, int32, uint32, uint32) int32](x, "dns_query"),
		sigTake:      guestCall[func(context.Context) int64](x, "sig_take"),
		sigWatch:     guestCall[func(context.Context, int64, int64)](x, "sig_watch"),
		sigWait:      guestCall[func(context.Context, int64, int32) int32](x, "sig_wait"),
		alarm:        guestCall[func(context.Context, int32) int32](x, "alarm"),
		extDefs:      guestCall[func(context.Context, wasi.Module, uint32, int32) int32](x, "ext_defs"),
		extProblem:   guestCall[func(context.Context, wasi.Module, uint32, int32)](x, "ext_problem"),
		fnRequest:    guestCall[func(context.Context, int32)](x, "fn_request"),
		fnCall:       guestCall[func(context.Context, wasi.Module, int32, int32, uint32, int32) int32](x, "fn_call"),
		fnResume:     guestCall[func(context.Context, wasi.Module, int32, uint32, int32) int32](x, "fn_resume"),
		fnTake:       guestCall[func(context.Context, wasi.Module, uint32, int32) int32](x, "fn_take"),
		objRelease:   guestCall[func(context.Context, int64)](x, "obj_release"),
		fnCollect:    guestCall[func(context.Context) int32](x, "fn_collect"),
	}
}

func (h *guestImports) Set_timeout(m *base.Module, l0 int32) {
	h.setTimeout(h.ctx, l0)
}

func (h *guestImports) Yield(m *base.Module) {
	h.yield(h.ctx)
}

func (h *guestImports) Sock_open(m *base.Module, l0 int32, l1 int32) int32 {
	return h.sockOpen(h.ctx, l0, l1)
}

func (h *guestImports) Sock_pair(m *base.Module, l0 int32, l1 int32) int32 {
	return h.sockPair(h.ctx, l0, l1)
}

func (h *guestImports) Sock_connect(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32) int32 {
	return h.sockConnect(h.ctx, guestModule{m}, l0, uint32(l1), uint32(l2), l3)
}

func (h *guestImports) Sock_bind(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.sockBind(h.ctx, guestModule{m}, l0, uint32(l1), uint32(l2))
}

func (h *guestImports) Sock_listen(m *base.Module, l0 int32, l1 int32) int32 {
	return h.sockListen(h.ctx, l0, l1)
}

func (h *guestImports) Sock_accept(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.sockAccept(h.ctx, l0, l1, l2)
}

func (h *guestImports) Sock_name(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32) int32 {
	return h.sockName(h.ctx, guestModule{m}, l0, l1, uint32(l2), uint32(l3), uint32(l4))
}

func (h *guestImports) Sock_getopt(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.sockGetopt(h.ctx, guestModule{m}, l0, l1, uint32(l2))
}

func (h *guestImports) Sock_setopt(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.sockSetopt(h.ctx, l0, l1, l2)
}

func (h *guestImports) Sock_recv(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32, l5 int32, l6 int32) int32 {
	return h.sockRecv(h.ctx, guestModule{m}, l0, uint32(l1), l2, l3, uint32(l4), uint32(l5), uint32(l6))
}

func (h *guestImports) Sock_send(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32, l5 int32) int32 {
	return h.sockSend(h.ctx, guestModule{m}, l0, uint32(l1), l2, l3, uint32(l4), uint32(l5))
}

func (h *guestImports) Sock_shutdown(m *base.Module, l0 int32, l1 int32) int32 {
	return h.sockShutdown(h.ctx, l0, l1)
}

func (h *guestImports) Sock_close(m *base.Module, l0 int32) int32 {
	return h.sockClose(h.ctx, l0)
}

func (h *guestImports) Sock_poll(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32) int32 {
	return h.sockPoll(h.ctx, guestModule{m}, uint32(l0), uint32(l1), uint32(l2), l3, l4)
}

func (h *guestImports) Dns_lookup(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32) int32 {
	return h.dnsLookup(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2, uint32(l3), uint32(l4))
}

func (h *guestImports) Dns_reverse(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32) int32 {
	return h.dnsReverse(h.ctx, guestModule{m}, uint32(l0), uint32(l1), uint32(l2), uint32(l3))
}

func (h *guestImports) Pipe_open(m *base.Module, l0 int32, l1 int32) int32 {
	return h.pipeOpen(h.ctx, l0, l1)
}

func (h *guestImports) Proc_spawn(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32, l5 int32, l6 int32, l7 int32, l8 int32, l9 int32, l10 int32, l11 int32) int32 {
	return h.procSpawn(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2, uint32(l3), uint32(l4), uint32(l5), uint32(l6), uint32(l7), uint32(l8), uint32(l9), l10, uint32(l11))
}

func (h *guestImports) Proc_wait(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.procWait(h.ctx, guestModule{m}, l0, l1, uint32(l2))
}

func (h *guestImports) Proc_kill(m *base.Module, l0 int32, l1 int32) int32 {
	return h.procKill(h.ctx, l0, l1)
}

func (h *guestImports) User_ids(m *base.Module, l0 int32, l1 int32) int32 {
	return h.userIds(h.ctx, guestModule{m}, uint32(l0), l1)
}

func (h *guestImports) User_get(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32, l5 int32) int32 {
	return h.userGet(h.ctx, guestModule{m}, l0, l1, uint32(l2), uint32(l3), uint32(l4), l5)
}

func (h *guestImports) File_lock(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32) int32 {
	return h.fileLock(h.ctx, guestModule{m}, l0, uint32(l1), uint32(l2), l3)
}

func (h *guestImports) File_unlock(m *base.Module, l0 int32) int32 {
	return h.fileUnlock(h.ctx, l0)
}

func (h *guestImports) Host_name(m *base.Module, l0 int32, l1 int32) int32 {
	return h.hostName(h.ctx, guestModule{m}, uint32(l0), l1)
}

func (h *guestImports) Path_stat(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32) int32 {
	return h.pathStat(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2, uint32(l3))
}

func (h *guestImports) Path_access(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.pathAccess(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2)
}

func (h *guestImports) Path_chmod(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.pathChmod(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2)
}

func (h *guestImports) Path_chown(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32) int32 {
	return h.pathChown(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2, l3, l4)
}

func (h *guestImports) Dns_query(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32, l4 int32, l5 int32) int32 {
	return h.dnsQuery(h.ctx, guestModule{m}, uint32(l0), uint32(l1), l2, l3, uint32(l4), uint32(l5))
}

func (h *guestImports) Sig_take(m *base.Module) int64 {
	return h.sigTake(h.ctx)
}

func (h *guestImports) Sig_watch(m *base.Module, l0 int64, l1 int64) {
	h.sigWatch(h.ctx, l0, l1)
}

func (h *guestImports) Sig_wait(m *base.Module, l0 int64, l1 int32) int32 {
	return h.sigWait(h.ctx, l0, l1)
}

func (h *guestImports) Alarm(m *base.Module, l0 int32) int32 {
	return h.alarm(h.ctx, l0)
}

func (h *guestImports) Ext_defs(m *base.Module, l0 int32, l1 int32) int32 {
	return h.extDefs(h.ctx, guestModule{m}, uint32(l0), l1)
}

func (h *guestImports) Ext_problem(m *base.Module, l0 int32, l1 int32) {
	h.extProblem(h.ctx, guestModule{m}, uint32(l0), l1)
}

func (h *guestImports) Fn_request(m *base.Module, l0 int32) {
	h.fnRequest(h.ctx, l0)
}

func (h *guestImports) Fn_call(m *base.Module, l0 int32, l1 int32, l2 int32, l3 int32) int32 {
	return h.fnCall(h.ctx, guestModule{m}, l0, l1, uint32(l2), l3)
}

func (h *guestImports) Fn_resume(m *base.Module, l0 int32, l1 int32, l2 int32) int32 {
	return h.fnResume(h.ctx, guestModule{m}, l0, uint32(l1), l2)
}

func (h *guestImports) Fn_collect(m *base.Module) int32 {
	return h.fnCollect(h.ctx)
}

func (h *guestImports) Fn_take(m *base.Module, l0 int32, l1 int32) int32 {
	return h.fnTake(h.ctx, guestModule{m}, uint32(l0), l1)
}

func (h *guestImports) Obj_release(m *base.Module, l0 int64) {
	h.objRelease(h.ctx, l0)
}
