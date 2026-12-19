package encoder

import (
	"strings"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestStaticDictionarySearchAndTransforms(t *testing.T) {
	var dict common.EncoderDictionary
	initEncoderDictionary(&dict)
	words := dict.Words
	for _, text := range []string{
		"time", "time ", "time.", "time,", "time'", "time and ", "Time ",
		" time,", ".time(", " Time ", " the time of the ", ".com/time",
		"e time ", "s time ", ", time ", "\u00a0time", "transformation ",
	} {
		// Search the exact input and each shorter logical limit. No padding
		// is required, and bytes past the limit must not complete a suffix.
		data := []byte(text)
		for limit := len(data); limit >= 4; limit-- {
			var matches [common.MaxStaticDictionaryMatchLen + 1]uint32
			common.FindAllStaticDictionaryMatches(&dict, data, 4, uint(limit), matches[:])
			if limit == len(data) && matches[limit] == common.KInvalidMatch {
				t.Fatalf("%q: missing full match", text)
			}
			for length, match := range matches {
				if match == common.KInvalidMatch {
					continue
				}
				base := match & 31
				count := uint32(1) << words.Size_bits_by_length[base]
				id := match >> 5
				start := words.Offsets_by_length[base] + base*(id%count)
				var out [common.MaxStaticDictionaryMatchLen + 1]byte
				n := common.TransformDictionaryWord(out[:], words.Data[start:], int(base), int(id/count))
				if n != length || !strings.HasPrefix(text[:limit], string(out[:n])) {
					t.Fatalf("%q: length %d match decoded as %q", text[:limit], length, out[:n])
				}
			}
		}
	}
}
