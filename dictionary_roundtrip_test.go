package brotli

import (
	"bytes"
	"io"
	"testing"
)

func TestDictionaryHeavyStreamRoundTrip(t *testing.T) {
	pattern := []byte("time Time TIME time. time, time's down down life left back code " +
		"timing  downing  lifed  backed  the quick brown fox jumps over the lazy dog; ")
	src := bytes.Repeat(pattern, 128)
	for _, q := range []int{5, 6, 9, 10, 11} {
		wire := Encode(nil, src, q)
		got, err := Decode(nil, wire)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("Q%d block decode: len=%d err=%v", q, len(got), err)
		}
		for _, chunk := range []int{1, 7, 29, 64} {
			r := NewReader(fragmentedInput{bytes.NewReader(wire), chunk})
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d stream chunk %d: len=%d err=%v", q, chunk, len(got), err)
			}
		}
		if _, err := DecodeLimit(nil, wire, len(src)-1); err == nil {
			t.Fatalf("Q%d accepted output one byte below decoded size", q)
		}
	}
}
