package common

import (
	"encoding/binary"
)

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

const MaxStaticDictionaryMatchLen = 37

const KInvalidMatch uint32 = 0

const (
	kDictNumBits          = 15
	kDictHashMul32 uint32 = 0x1e35a7bd
)

func hash(data []byte) uint32 {
	var h uint32 = binary.LittleEndian.Uint32(data) * kDictHashMul32

	/* The higher bits contain more mixture from the multiplication,
	   so we take our results from there. */
	return h >> uint(32-kDictNumBits)
}

func addMatch(distance uint, len uint, len_code uint, matches []uint32) {
	var match uint32 = uint32(distance<<5) + uint32(len_code)
	if old := matches[len]; old == KInvalidMatch || match < old {
		matches[len] = match
	}
}

// The dictionary hash indexes the word without affixes. Group suffixes
// by first byte so a match need only check a few of the RFC transforms.
// Transform zero is the identity and ends each list.
var suffixIndex = func() (index struct {
	first [256]byte
	next  [len(transforms)]byte
}) {
	for i, t := range transforms {
		if len(t.prefix) > 1 || t.suffix == "" || (t.kind != TransformIdentity && t.kind != TransformUppercaseFirst && t.kind != TransformUppercaseAll) {
			continue
		}
		b := t.suffix[0]
		index.next[i], index.first[b] = index.first[b], byte(i)
	}
	return index
}()

func matchSuffixes(prefix string, kind byte, tail []byte, id, n, l uint, matches []uint32) {
	if len(tail) == 0 {
		return
	}
	for i := suffixIndex.first[tail[0]]; i != 0; i = suffixIndex.next[i] {
		t := &transforms[i]
		if t.kind == kind && t.prefix == prefix && len(tail) >= len(t.suffix) && string(tail[:len(t.suffix)]) == t.suffix {
			addMatch(id+uint(i)*n, l+uint(len(prefix)+len(t.suffix)), l, matches)
		}
	}
}

// Only ASCII case transformations appear in the encoder's lookup table.
func isMatch(d *Dictionary, w DictWord, data []byte, limit uint) bool {
	l := uint(w.Len)
	if l > limit {
		return false
	}
	offset := uint(d.Offsets_by_length[l]) + l*uint(w.Idx)
	word := d.Data[offset : offset+l]
	switch w.Transform {
	case TransformIdentity:
		return string(word) == string(data[:l])
	case TransformUppercaseFirst:
		return word[0] >= 'a' && word[0] <= 'z' && word[0]^32 == data[0] && string(word[1:]) == string(data[1:l])
	default:
		for i, b := range word {
			if b >= 'a' && b <= 'z' {
				b ^= 32
			}
			if b != data[i] {
				return false
			}
		}
		return true
	}
}

// FindAllStaticDictionaryMatches records the cheapest dictionary reference
// for each length. The hash covers the first four bytes of the word, so
// prefixes require a separate lookup after skipping the prefix.
func FindAllStaticDictionaryMatches(d *EncoderDictionary, data []byte, minLength, limit uint, matches []uint32) bool {
	if limit < 4 {
		return false
	}
	data = data[:limit]
	found := false
	for offset := d.Buckets[hash(data)]; offset != 0; {
		w := nextWord(&offset)
		l, id := uint(w.Len), uint(w.Idx)
		n := uint(1) << d.Words.Size_bits_by_length[l]
		if w.Transform != TransformIdentity {
			if !isMatch(d.Words, w, data, limit) {
				continue
			}
			transform := uint(9)
			if w.Transform == TransformUppercaseAll {
				transform = 44
			}
			addMatch(id+transform*n, l, l, matches)
			matchSuffixes("", w.Transform, data[l:], id, n, l, matches)
			found = true
			continue
		}

		start := uint(d.Words.Offsets_by_length[l]) + l*id
		matched := FindMatchLengthWithLimit(d.Words.Data[start:], data, min(l, limit))
		if matched == l {
			addMatch(id, l, l, matches)
			matchSuffixes("", TransformIdentity, data[l:], id, n, l, matches)
			found = true
		}
		// Transform 49 replaces the last letter with "ing ".
		if matched >= l-1 && limit >= l+3 && string(data[l-1:l+3]) == "ing " {
			addMatch(id+49*n, l+3, l, matches)
			found = true
		}
		for cut := max(1, l-matched); cut <= TransformOmitLast9 && cut+minLength <= l; cut++ {
			addMatch(id+uint(CutoffTransforms[cut])*n, l-cut, l, matches)
			found = true
		}
	}

	if limit >= 5 && (data[0] == ' ' || data[0] == '.') {
		found = matchPrefixed(d, data, 1, matches) || found
	}
	if limit >= 6 {
		switch string(data[:2]) {
		case "e ", "s ", ", ", "\u00a0":
			found = matchPrefixed(d, data, 2, matches) || found
		}
	}
	if limit >= 9 && (string(data[:5]) == " the " || string(data[:5]) == ".com/") {
		found = matchPrefixed(d, data, 5, matches) || found
	}
	return found
}

// The high bit marks the last word in a hash bucket.
func nextWord(offset *uint16) DictWord {
	w := StaticDictionaryWords[*offset]
	*offset++
	if w.Len&0x80 != 0 {
		*offset = 0
	}
	w.Len &= 0x1f
	return w
}

func matchPrefixed(d *EncoderDictionary, data []byte, skip uint, matches []uint32) bool {
	found := false
	body := data[skip:]
	for offset := d.Buckets[hash(body)]; offset != 0; {
		w := nextWord(&offset)
		if w.Transform != TransformIdentity && !(skip == 1 && data[0] == ' ') {
			continue
		}
		if !isMatch(d.Words, w, body, uint(len(body))) {
			continue
		}
		l, id := uint(w.Len), uint(w.Idx)
		n := uint(1) << d.Words.Size_bits_by_length[l]
		tail := body[l:]
		var transform uint
		switch string(data[:skip]) {
		case " ":
			transform = 6
			if w.Transform == TransformUppercaseFirst {
				transform = 30
			} else if w.Transform == TransformUppercaseAll {
				transform = 85
			}
			matchSuffixes(" ", w.Transform, tail, id, n, l, matches)
		case ".":
			transform = 32
			matchSuffixes(".", TransformIdentity, tail, id, n, l, matches)
		case "\u00a0":
			transform = 102
		case ".com/":
			transform = 72
		case " the ":
			transform = 41
			if len(tail) >= 4 && string(tail[:4]) == " of " {
				addMatch(id+62*n, l+9, l, matches)
				if len(tail) >= 8 && string(tail[4:8]) == "the " {
					addMatch(id+73*n, l+13, l, matches)
				}
			}
		default: // "e ", "s " and ", " all require a trailing space.
			if len(tail) == 0 || tail[0] != ' ' {
				continue
			}
			transform = 13
			if data[0] == 'e' {
				transform = 18
			} else if data[0] == 's' {
				transform = 7
			}
		}
		addMatch(id+transform*n, l+skip+uint(len(transforms[transform].suffix)), l, matches)
		found = true
	}
	return found
}
