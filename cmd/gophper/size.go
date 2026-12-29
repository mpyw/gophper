package main

import (
	"fmt"
	"strconv"
	"strings"
)

// parseSize reads a byte count such as 64M or 1G. "0" means no limit: -1.
//
//declscope:shared // serve.go, server.go
func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	mult := int64(1)
	for suffix, m := range map[string]int64{"K": 1 << 10, "M": 1 << 20, "G": 1 << 30} {
		if v, ok := strings.CutSuffix(s, suffix); ok {
			s, mult = v, m
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("want a size such as 64M, got %q", s)
	}
	if n == 0 {
		return -1, nil
	}
	return n * mult, nil
}
