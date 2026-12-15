package collector

// pciVendorNVIDIA is NVIDIA's PCI vendor ID, as DXGI reports it in
// DXGI_ADAPTER_DESC1.VendorId.
const pciVendorNVIDIA = 0x10DE

// dxgiAdapter is one adapter from DXGI enumeration, with what is needed to
// merge it against the NVIDIA-specific path.
type dxgiAdapter struct {
	snap GPUSnapshot
	// luid is the PDH instance fragment ("luid_0x…_0x…") used to match the
	// adapter to its \GPU Engine utilisation counters.
	luid   string
	vendor uint32
}

// mergeGPUs combines the NVIDIA-specific results (NVML or nvidia-smi) with the
// generic DXGI adapter list.
//
// A DXGI NVIDIA adapter is dropped only when the NVIDIA path actually returned a
// GPU: that path reports far more (temperature, power, clocks), so showing both
// would list the same card twice.  When it returned nothing — no driver tools,
// a driver/NVML mismatch, an nvidia-smi timeout — the DXGI entry is the only
// view of the card and is kept.  Deciding on whether nvidia-smi merely existed,
// as this used to, made a GPU vanish from both paths whenever the tool failed.
//
// Matching is by PCI vendor ID rather than by "NVIDIA" in the name, which a
// driver is free to word differently.
func mergeGPUs(nvidia []GPUSnapshot, dxgi []dxgiAdapter) []GPUSnapshot {
	out := make([]GPUSnapshot, 0, len(nvidia)+len(dxgi))
	out = append(out, nvidia...)
	for _, a := range dxgi {
		if len(nvidia) > 0 && a.vendor == pciVendorNVIDIA {
			continue
		}
		out = append(out, a.snap)
	}
	return out
}
