//declscope:namespace engine

package gophper

import (
	"context"
	"strings"
	"testing"
)

// TestNewEngineFails: a gophper-wasm of another ABI version.
func TestNewEngineFails(t *testing.T) {
	abi := engineWASMABIVersion
	t.Cleanup(func() { engineWASMABIVersion = abi })
	engineWASMABIVersion = engineABIVersion + 1
	if _, err := NewEngine(context.Background(), EngineConfig{}); err == nil || !strings.Contains(err.Error(), "use matching versions") {
		t.Errorf("another ABI: %v", err)
	}
}
