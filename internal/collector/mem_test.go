package collector

import (
	"encoding/binary"
	"testing"
)

func pageFileRecord(next, total, used uint32, nameLen int) []byte {
	b := make([]byte, 32+nameLen)
	binary.LittleEndian.PutUint32(b[0:], next)
	binary.LittleEndian.PutUint32(b[4:], total)
	binary.LittleEndian.PutUint32(b[8:], used)
	return b
}

func TestParsePageFiles(t *testing.T) {
	two := append(pageFileRecord(48, 1000, 250, 16), pageFileRecord(0, 500, 50, 16)...)
	tests := []struct {
		name            string
		buf             []byte
		wantTot, wantIn uint64
	}{
		{"no pagefile", nil, 0, 0},
		{"one", pageFileRecord(0, 1000, 250, 20), 1000, 250},
		{"two", two, 1500, 300},
		// A NextEntryOffset pointing past the buffer must stop the walk, not panic.
		{"offset past end", pageFileRecord(4096, 1000, 250, 0), 1000, 250},
		{"truncated record", []byte{0, 0, 0, 0, 1}, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tot, in := parsePageFiles(tc.buf)
			if tot != tc.wantTot || in != tc.wantIn {
				t.Errorf("got %d/%d pages, want %d/%d", in, tot, tc.wantIn, tc.wantTot)
			}
		})
	}
}
