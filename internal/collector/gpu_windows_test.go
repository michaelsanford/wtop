//go:build windows

package collector

import (
	"path/filepath"
	"strings"
	"testing"
)

// nvidia-smi must come from a fixed driver location, never a PATH search that
// would also accept a planted nvidia-smi.bat.
func TestNvidiaSmiPath_IsAbsoluteExe(t *testing.T) {
	p := nvidiaSmiPath()
	if p == "" {
		t.Skip("no NVIDIA driver installed")
	}
	if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Base(p), "nvidia-smi.exe") {
		t.Errorf("nvidiaSmiPath() = %q, want an absolute path to nvidia-smi.exe", p)
	}
}
