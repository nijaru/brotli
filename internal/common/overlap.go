package common

import (
	"bytes"
	"unsafe"
)

// PreserveInput keeps unread input intact when writing into dst. Callers
// pass the whole writable region, not just the current destination length.
func PreserveInput(dst, src []byte) []byte {
	if len(dst) == 0 || len(src) == 0 {
		return src
	}
	// Compare addresses only; no pointer is reconstructed from an integer.
	x := uintptr(unsafe.Pointer(unsafe.SliceData(dst)))
	y := uintptr(unsafe.Pointer(unsafe.SliceData(src)))
	if x-y < uintptr(len(src)) || y-x < uintptr(len(dst)) {
		return bytes.Clone(src)
	}
	return src
}
