package hostipc

import (
	"os"
	"testing"
)

func TestPermissionAllows(t *testing.T) {
	owner := permissionUser{uid: 1, gid: 1}
	member := permissionUser{uid: 2, gid: 9, groups: []uint32{8, 5}}
	other := permissionUser{uid: 3, gid: 3}
	for _, tt := range []struct {
		name       string
		who        permissionUser
		mode, want int32
		allowed    bool
	}{
		{"owner reads", owner, 0o600, permissionRead, true},
		{"owner writes", owner, 0o600, permissionWrite, true},
		{"owner without the bit", owner, 0o477, permissionWrite, false},
		{"no bits asked for", owner, 0, 0, true},
		{"any class asks", owner, 0o600, 0o006, true},
		{"creator", permissionUser{uid: 4}, 0o600, permissionWrite, true},
		{"group", permissionUser{uid: 2, gid: 5}, 0o640, permissionRead, true},
		{"one of the groups", member, 0o640, permissionRead, true},
		{"group cannot write", member, 0o642, permissionWrite, false},
		{"creator's group", permissionUser{uid: 2, gid: 6}, 0o640, permissionRead, true},
		{"others", other, 0o604, permissionRead, true},
		{"others cannot", other, 0o660, permissionRead, false},
		{"root", permissionUser{}, 0, permissionRead | permissionWrite, true},
	} {
		p := permission{uid: 1, gid: 5, creatorUID: 4, creatorGID: 6, mode: tt.mode}
		if got := p.allows(tt.who, tt.want); got != tt.allowed {
			t.Errorf("%s: %v", tt.name, got)
		}
	}
}

func TestPermissionOwns(t *testing.T) {
	p := permission{uid: 1, creatorUID: 2}
	for uid, want := range map[uint32]bool{0: true, 1: true, 2: true, 3: false} {
		if got := p.owns(permissionUser{uid: uid}); got != want {
			t.Errorf("uid %d: %v", uid, got)
		}
	}
}

func TestPermissionCurrentUser(t *testing.T) {
	want := uint32(permissionNoUID)
	if os.Getuid() >= 0 {
		want = uint32(os.Getuid())
	}
	if u := permissionCurrentUser(); u.uid != want {
		t.Errorf("uid %d, want %d", u.uid, want)
	}
}
