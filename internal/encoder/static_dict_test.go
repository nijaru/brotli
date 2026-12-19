package encoder

import (
	"strings"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestStaticDictionarySearchAndTransforms(t *testing.T) {
	dict := common.EncoderDictionary{}
	initEncoderDictionary(&dict)
	words := dict.Words
	base := words.Data[words.Offsets_by_length[4] : words.Offsets_by_length[4]+4]
	if string(base) != "time" {
		t.Fatalf("unexpected first four-byte dictionary word %q", base)
	}
	for _, tc := range []struct {
		data string
		len  int
	}{
		{"time", 4},
		{"time ", 5},
		{"time.", 5},
		{"time,", 5},
		{"time'", 5},
	} {
		data := []byte(tc.data + strings.Repeat(" ", 24))
		var matches [common.MaxStaticDictionaryMatchLen + 1]uint32
		if !common.FindAllStaticDictionaryMatches(&dict, data, 4, uint(len(data)), matches[:]) {
			t.Fatalf("%q: no dictionary match", tc.data)
		}
		if tc.len < len(matches) && matches[tc.len] == common.KInvalidMatch {
			t.Fatalf("%q: missing length %d match", tc.data, tc.len)
		}
	}
	// Longer dictionary words exercise omit-last/prefix/suffix transforms
	// and every transform id must stay within the caller's buffer.
	long := []byte("transformation")
	if !common.FindAllStaticDictionaryMatches(&dict, append(long, ' '), 4, uint(len(long)+1), make([]uint32, common.MaxStaticDictionaryMatchLen+1)) {
		t.Fatal("transformation: no dictionary match")
	}
	trans := common.GetTransforms()
	for i := 0; i < int(trans.Num_transforms); i++ {
		var out [128]byte
		n := common.TransformDictionaryWord(out[:], long, len(long), trans, i)
		if n < 0 || n > len(out) {
			t.Fatalf("transform %d produced %d bytes", i, n)
		}
	}
}
