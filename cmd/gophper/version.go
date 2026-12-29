package main

import (
	"runtime"
	"runtime/debug"
	"strings"

	phpwasm "github.com/mpyw/gophper-wasm"
)

// version is the release, set by goreleaser with -ldflags "-X
// main.version=...".
var version string

// versionText is the release, or the module version go install built. A
// bug report needs what is inside too: the PHP release, the gophper-wasm
// build of it, and Go with the platform.
//
//declscope:shared // main.go
func versionText() string {
	v := version
	info, ok := debug.ReadBuildInfo()
	if v == "" {
		v = "(devel)"
		if ok && info.Main.Version != "" {
			v = info.Main.Version
		}
	} else if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	inside := []string{"PHP " + phpwasm.PHPVersion}
	for _, path := range []string{"github.com/mpyw/gophper-wasm"} {
		inside = append(inside, moduleVersion(info, ok, path))
	}
	inside = append(inside, runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	return v + " (" + strings.Join(inside, ", ") + ")"
}

// moduleVersion names a dependency with its version, as linked in.
func moduleVersion(info *debug.BuildInfo, ok bool, path string) string {
	name := path[strings.LastIndexByte(path, '/')+1:]
	if ok {
		for _, m := range info.Deps {
			if m.Path != path {
				continue
			}
			if m.Replace != nil {
				m = m.Replace
			}
			if m.Version != "" {
				return name + " " + m.Version
			}
		}
	}
	return name + " (devel)"
}
