// Package gophper runs the PHP interpreter with no cgo: php-src, compiled to
// WebAssembly and translated to Go.
//
// An [Engine] runs PHP many times, each in a fresh instance.
// An [Extension] gives it functions and classes written in Go.
// The package server serves PHP apps over HTTP and FastCGI on top of it.
//
// The guides are at https://mpyw.github.io/gophper/.
package gophper
