package common

import (
	"testing"

	"github.com/nijaru/brotli/internal/common/tables"
)

func TestDictionaryIndexes(t *testing.T) {
	d := GetDictionary()
	word := func(length int, id uint16) []byte {
		if length < 4 || length > 24 || id >= 1<<d.Size_bits_by_length[length] {
			t.Fatalf("invalid dictionary word %d:%d", length, id)
		}
		start := int(d.Offsets_by_length[length]) + length*int(id)
		return d.Data[start : start+length]
	}
	// The shallow matcher has two slots per 14-bit hash.
	for slot, entry := range tables.StaticDictionaryHash {
		if entry != 0 && int(hash(word(int(entry&31), entry>>5)))>>1 != slot>>1 {
			t.Fatalf("wrong word in slot %d", slot)
		}
	}
	// The full index stores consecutive, terminated runs after a sentinel.
	next := 1
	for key, start := range tables.StaticDictionaryBuckets {
		if start == 0 {
			continue
		}
		if int(start) != next {
			t.Fatalf("bucket %d starts at %d, want %d", key, start, next)
		}
		for offset := start; offset != 0; next++ {
			w := nextWord(&offset)
			base := word(int(w.Len), w.Idx)
			var buf [MaxStaticDictionaryMatchLen]byte
			transform := 0
			switch w.Transform {
			case TransformIdentity:
			case TransformUppercaseFirst:
				transform = 9
			case TransformUppercaseAll:
				transform = 44
			default:
				t.Fatalf("unexpected transform %d", w.Transform)
			}
			n := TransformDictionaryWord(buf[:], base, len(base), transform)
			if int(hash(buf[:n])) != key || !isMatch(d, w, buf[:n], uint(n)) {
				t.Fatalf("bucket %d: invalid entry %+v", key, w)
			}
		}
	}
	if next != len(tables.StaticDictionaryWords) {
		t.Fatalf("unindexed words at %d", next)
	}
}
