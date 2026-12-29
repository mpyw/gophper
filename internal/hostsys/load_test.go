package hostsys

import (
	"context"
	"errors"
	"math"
	"runtime"
	"testing"

	"github.com/mpyw/gophper/internal/wasi"
)

func TestLoadAverage(t *testing.T) {
	m := newGuest(t)
	read := loadOSAverage
	defer func() { loadOSAverage = read }()

	loadOSAverage = func() ([3]float64, error) { return [3]float64{0.5, 1.25, 20}, nil }
	if n := loadAverage(context.Background(), m, 64); n != 0 {
		t.Fatalf("got %d", n)
	}
	for i, want := range []float64{0.5, 1.25, 20} {
		low, _ := m.Memory().ReadUint32Le(64 + uint32(i)*8)
		high, _ := m.Memory().ReadUint32Le(68 + uint32(i)*8)
		if got := math.Float64frombits(uint64(high)<<32 | uint64(low)); got != want {
			t.Errorf("average %d: %v, want %v", i, got, want)
		}
	}

	loadOSAverage = func() (avg [3]float64, err error) { return avg, errors.New("none") }
	if n := loadAverage(context.Background(), m, 64); n != -wasi.ENOSYS {
		t.Errorf("without averages: %d, want %d", n, -wasi.ENOSYS)
	}
}

func TestLoadRead(t *testing.T) {
	avg, err := loadRead()
	switch runtime.GOOS {
	case "linux", "darwin":
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range avg {
			if v < 0 || v > 100000 {
				t.Errorf("average %d is %v", i, v)
			}
		}
	default:
		if err == nil {
			t.Errorf("got %v", avg)
		}
	}
}
