package hostipc

import (
	"os"
	"slices"
)

// Modes to ask for: everybody's bit, which allows shifts to the right class.
const (
	//declscope:shared // each kind of object asks for it
	permissionRead int32 = 0o444
	//declscope:shared // each kind of object asks for it
	permissionWrite int32 = 0o222
	// permissionBits are the bits of a mode that a script sets.
	//
	//declscope:shared // ipc.go
	permissionBits int32 = 0o777
)

// permissionNoUID stands for the uid and gid on Windows, which has none. It
// is what internal/hostsys tells PHP.
const permissionNoUID = 1000

// permissionUser is who asks for an object.
//
//declscope:shared // ipc.go keeps one for each instance
type permissionUser struct {
	uid, gid uint32
	//declscope:private
	groups []uint32
}

// permissionCurrentUser is the user of this process.
//
//declscope:shared // ipc.go
func permissionCurrentUser() permissionUser {
	if os.Getuid() < 0 {
		return permissionUser{uid: permissionNoUID, gid: permissionNoUID}
	}
	u := permissionUser{uid: uint32(os.Getuid()), gid: uint32(os.Getgid())}
	groups, _ := os.Getgroups() // Without them, only the gid counts.
	for _, g := range groups {
		u.groups = append(u.groups, uint32(g))
	}
	return u
}

// root reports whether nothing is refused to u.
//
//declscope:shared // ipc.go
func (u permissionUser) root() bool { return u.uid == 0 }

func (u permissionUser) in(gid uint32) bool { return u.gid == gid || slices.Contains(u.groups, gid) }

// permission is the struct ipc_perm of an object, and its id.
//
//declscope:shared // each kind of object embeds it
type permission struct {
	id                     int32
	key                    int32
	uid, gid               uint32
	creatorUID, creatorGID uint32
	mode                   int32
}

func (p *permission) access() *permission { return p }

// owns reports whether u may change or remove the object.
//
//declscope:shared // ipc.go
func (p *permission) owns(u permissionUser) bool {
	return u.root() || u.uid == p.uid || u.uid == p.creatorUID
}

// allows checks the bits of a mode, in any class, against the class of u.
//
//declscope:shared // each kind of object
func (p *permission) allows(u permissionUser, mode int32) bool {
	want := (mode>>6 | mode>>3 | mode) & 7
	granted := p.mode
	switch {
	case u.root():
		return true
	case u.uid == p.uid || u.uid == p.creatorUID:
		granted >>= 6
	case u.in(p.gid) || u.in(p.creatorGID):
		granted >>= 3
	}
	return want&^granted == 0
}
