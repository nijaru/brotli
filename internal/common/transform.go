package common

const (
	TransformIdentity       = 0
	TransformOmitLast1      = 1
	TransformOmitLast2      = 2
	TransformOmitLast3      = 3
	TransformOmitLast4      = 4
	TransformOmitLast5      = 5
	TransformOmitLast6      = 6
	TransformOmitLast7      = 7
	TransformOmitLast8      = 8
	TransformOmitLast9      = 9
	TransformUppercaseFirst = 10
	TransformUppercaseAll   = 11
	TransformOmitFirst1     = 12
	TransformOmitFirst2     = 13
	TransformOmitFirst3     = 14
	TransformOmitFirst4     = 15
	TransformOmitFirst5     = 16
	TransformOmitFirst6     = 17
	TransformOmitFirst7     = 18
	TransformOmitFirst8     = 19
	TransformOmitFirst9     = 20
)

// The index is the wire transform ID (RFC 7932, Appendix B).
var transforms = [...]struct {
	prefix string
	kind   byte
	suffix string
}{
	{"", TransformIdentity, ""},              // 0
	{"", TransformIdentity, " "},             // 1
	{" ", TransformIdentity, " "},            // 2
	{"", TransformOmitFirst1, ""},            // 3
	{"", TransformUppercaseFirst, " "},       // 4
	{"", TransformIdentity, " the "},         // 5
	{" ", TransformIdentity, ""},             // 6
	{"s ", TransformIdentity, " "},           // 7
	{"", TransformIdentity, " of "},          // 8
	{"", TransformUppercaseFirst, ""},        // 9
	{"", TransformIdentity, " and "},         // 10
	{"", TransformOmitFirst2, ""},            // 11
	{"", TransformOmitLast1, ""},             // 12
	{", ", TransformIdentity, " "},           // 13
	{"", TransformIdentity, ", "},            // 14
	{" ", TransformUppercaseFirst, " "},      // 15
	{"", TransformIdentity, " in "},          // 16
	{"", TransformIdentity, " to "},          // 17
	{"e ", TransformIdentity, " "},           // 18
	{"", TransformIdentity, "\""},            // 19
	{"", TransformIdentity, "."},             // 20
	{"", TransformIdentity, "\">"},           // 21
	{"", TransformIdentity, "\n"},            // 22
	{"", TransformOmitLast3, ""},             // 23
	{"", TransformIdentity, "]"},             // 24
	{"", TransformIdentity, " for "},         // 25
	{"", TransformOmitFirst3, ""},            // 26
	{"", TransformOmitLast2, ""},             // 27
	{"", TransformIdentity, " a "},           // 28
	{"", TransformIdentity, " that "},        // 29
	{" ", TransformUppercaseFirst, ""},       // 30
	{"", TransformIdentity, ". "},            // 31
	{".", TransformIdentity, ""},             // 32
	{" ", TransformIdentity, ", "},           // 33
	{"", TransformOmitFirst4, ""},            // 34
	{"", TransformIdentity, " with "},        // 35
	{"", TransformIdentity, "'"},             // 36
	{"", TransformIdentity, " from "},        // 37
	{"", TransformIdentity, " by "},          // 38
	{"", TransformOmitFirst5, ""},            // 39
	{"", TransformOmitFirst6, ""},            // 40
	{" the ", TransformIdentity, ""},         // 41
	{"", TransformOmitLast4, ""},             // 42
	{"", TransformIdentity, ". The "},        // 43
	{"", TransformUppercaseAll, ""},          // 44
	{"", TransformIdentity, " on "},          // 45
	{"", TransformIdentity, " as "},          // 46
	{"", TransformIdentity, " is "},          // 47
	{"", TransformOmitLast7, ""},             // 48
	{"", TransformOmitLast1, "ing "},         // 49
	{"", TransformIdentity, "\n\t"},          // 50
	{"", TransformIdentity, ":"},             // 51
	{" ", TransformIdentity, ". "},           // 52
	{"", TransformIdentity, "ed "},           // 53
	{"", TransformOmitFirst9, ""},            // 54
	{"", TransformOmitFirst7, ""},            // 55
	{"", TransformOmitLast6, ""},             // 56
	{"", TransformIdentity, "("},             // 57
	{"", TransformUppercaseFirst, ", "},      // 58
	{"", TransformOmitLast8, ""},             // 59
	{"", TransformIdentity, " at "},          // 60
	{"", TransformIdentity, "ly "},           // 61
	{" the ", TransformIdentity, " of "},     // 62
	{"", TransformOmitLast5, ""},             // 63
	{"", TransformOmitLast9, ""},             // 64
	{" ", TransformUppercaseFirst, ", "},     // 65
	{"", TransformUppercaseFirst, "\""},      // 66
	{".", TransformIdentity, "("},            // 67
	{"", TransformUppercaseAll, " "},         // 68
	{"", TransformUppercaseFirst, "\">"},     // 69
	{"", TransformIdentity, "=\""},           // 70
	{" ", TransformIdentity, "."},            // 71
	{".com/", TransformIdentity, ""},         // 72
	{" the ", TransformIdentity, " of the "}, // 73
	{"", TransformUppercaseFirst, "'"},       // 74
	{"", TransformIdentity, ". This "},       // 75
	{"", TransformIdentity, ","},             // 76
	{".", TransformIdentity, " "},            // 77
	{"", TransformUppercaseFirst, "("},       // 78
	{"", TransformUppercaseFirst, "."},       // 79
	{"", TransformIdentity, " not "},         // 80
	{" ", TransformIdentity, "=\""},          // 81
	{"", TransformIdentity, "er "},           // 82
	{" ", TransformUppercaseAll, " "},        // 83
	{"", TransformIdentity, "al "},           // 84
	{" ", TransformUppercaseAll, ""},         // 85
	{"", TransformIdentity, "='"},            // 86
	{"", TransformUppercaseAll, "\""},        // 87
	{"", TransformUppercaseFirst, ". "},      // 88
	{" ", TransformIdentity, "("},            // 89
	{"", TransformIdentity, "ful "},          // 90
	{" ", TransformUppercaseFirst, ". "},     // 91
	{"", TransformIdentity, "ive "},          // 92
	{"", TransformIdentity, "less "},         // 93
	{"", TransformUppercaseAll, "'"},         // 94
	{"", TransformIdentity, "est "},          // 95
	{" ", TransformUppercaseFirst, "."},      // 96
	{"", TransformUppercaseAll, "\">"},       // 97
	{" ", TransformIdentity, "='"},           // 98
	{"", TransformUppercaseFirst, ","},       // 99
	{"", TransformIdentity, "ize "},          // 100
	{"", TransformUppercaseAll, "."},         // 101
	{"\u00a0", TransformIdentity, ""},        // 102
	{" ", TransformIdentity, ","},            // 103
	{"", TransformUppercaseFirst, "=\""},     // 104
	{"", TransformUppercaseAll, "=\""},       // 105
	{"", TransformIdentity, "ous "},          // 106
	{"", TransformUppercaseAll, ", "},        // 107
	{"", TransformUppercaseFirst, "='"},      // 108
	{" ", TransformUppercaseFirst, ","},      // 109
	{" ", TransformUppercaseAll, "=\""},      // 110
	{" ", TransformUppercaseAll, ", "},       // 111
	{"", TransformUppercaseAll, ","},         // 112
	{"", TransformUppercaseAll, "("},         // 113
	{"", TransformUppercaseAll, ". "},        // 114
	{" ", TransformUppercaseAll, "."},        // 115
	{"", TransformUppercaseAll, "='"},        // 116
	{" ", TransformUppercaseAll, ". "},       // 117
	{" ", TransformUppercaseFirst, "=\""},    // 118
	{" ", TransformUppercaseAll, "='"},       // 119
	{" ", TransformUppercaseFirst, "='"},     // 120
}

const NumTransforms = len(transforms)

// CutoffTransforms maps the number of omitted trailing bytes to its
// transform ID. Entry zero is the identity.
var CutoffTransforms = func() (ids [TransformOmitLast9 + 1]byte) {
	for i, t := range transforms {
		if t.kind <= TransformOmitLast9 && t.prefix == "" && t.suffix == "" {
			ids[t.kind] = byte(i)
		}
	}
	return ids
}()

func toUpperCase(p []byte) int {
	if p[0] < 0xC0 {
		if p[0] >= 'a' && p[0] <= 'z' {
			p[0] ^= 32
		}

		return 1
	}

	/* An overly simplified uppercasing model for UTF-8. */
	if p[0] < 0xE0 {
		p[1] ^= 32
		return 2
	}

	/* An arbitrary transform for three byte characters. */
	p[2] ^= 5

	return 3
}

// TransformDictionaryWord applies one of the 121 RFC 7932 transforms.
// The built-in dictionary has no parameterized shift transforms.
func TransformDictionaryWord(dst, word []byte, n int, index int) int {
	t := &transforms[index]
	word = word[:n]
	switch {
	case t.kind <= TransformOmitLast9:
		word = word[:max(0, n-int(t.kind))]
	case t.kind >= TransformOmitFirst1:
		word = word[min(n, int(t.kind)-TransformOmitFirst1+1):]
	}

	start := copy(dst, t.prefix)
	end := start + copy(dst[start:], word)
	switch t.kind {
	case TransformUppercaseFirst:
		toUpperCase(dst[start:])
	case TransformUppercaseAll:
		for i := start; i < end; {
			i += toUpperCase(dst[i:])
		}
	}
	return end + copy(dst[end:], t.suffix)
}
