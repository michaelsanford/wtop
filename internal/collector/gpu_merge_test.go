package collector

import (
	"slices"
	"testing"
)

func names(gs []GPUSnapshot) []string {
	out := make([]string, len(gs))
	for i, g := range gs {
		out[i] = g.Name
	}
	return out
}

func TestMergeGPUs(t *testing.T) {
	nv := []GPUSnapshot{{Name: "RTX (NVML)", Source: GPUSourceNvidiaSmi}}
	dx := []dxgiAdapter{
		{snap: GPUSnapshot{Name: "RTX (DXGI)"}, vendor: pciVendorNVIDIA},
		{snap: GPUSnapshot{Name: "Intel Arc"}, vendor: 0x8086},
	}

	tests := []struct {
		name   string
		nvidia []GPUSnapshot
		dxgi   []dxgiAdapter
		want   []string
	}{
		{"NVIDIA path wins over its DXGI duplicate", nv, dx, []string{"RTX (NVML)", "Intel Arc"}},
		// nvidia-smi present but failing used to hide the card from both paths.
		{"failed NVIDIA path keeps the DXGI entry", nil, dx, []string{"RTX (DXGI)", "Intel Arc"}},
		{"no NVIDIA hardware", nil, dx[1:], []string{"Intel Arc"}},
		{"nothing at all", nil, nil, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := names(mergeGPUs(tc.nvidia, tc.dxgi)); !slices.Equal(got, tc.want) {
				t.Errorf("mergeGPUs = %v, want %v", got, tc.want)
			}
		})
	}
}
