// Package gophper runs the PHP interpreter with no cgo: php-src, compiled to
// WebAssembly and translated to Go.
//
// An [Engine] runs PHP many times, each in a fresh instance.
// [FastCGIServer] serves PHP over FastCGI on top of it, like php-fpm.
package gophper
