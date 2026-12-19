package common

const (
	ModeLSB6 = iota
	ModeMSB6
	ModeUTF8
	ModeSigned
)

// Each half maps one preceding byte to its contribution to the six-bit
// literal context ID (RFC 7932, section 7.1).
type ContextLUT = *[512]byte

var contextTables = func() (tables [4][512]byte) {
	for i := range 256 {
		tables[ModeLSB6][i] = byte(i & 63)
		tables[ModeMSB6][i] = byte(i >> 2)
		last, previous := utf8Context(byte(i))
		tables[ModeUTF8][i], tables[ModeUTF8][256+i] = last, previous
	}
	start := 0
	for class, end := range [...]int{1, 16, 64, 128, 192, 240, 255, 256} {
		for i := start; i < end; i++ {
			tables[ModeSigned][i] = byte(class << 3)
			tables[ModeSigned][256+i] = byte(class)
		}
		start = end
	}
	return tables
}()

// ASCII uses 16 classes for the last byte and four for the preceding
// byte. Non-ASCII contexts distinguish continuation bytes and lead bytes.
func utf8Context(b byte) (byte, byte) {
	switch b {
	case '\t', '\n', '\r':
		return 4, 0
	case ' ':
		return 8, 0
	case '"', '\'':
		return 16, 1
	case '%':
		return 20, 1
	case '(', '<', '[', '{':
		return 24, 1
	case ')', '>', ']', '}':
		return 28, 1
	case ',', ';', ':':
		return 32, 1
	case '.':
		return 36, 1
	case '=':
		return 40, 1
	case 'A', 'E', 'I', 'O', 'U':
		return 48, 2
	case 'a', 'e', 'i', 'o', 'u':
		return 56, 3
	}
	switch {
	case b < 32 || b == 127:
		return 0, 0
	case b >= '0' && b <= '9':
		return 44, 2
	case b >= 'A' && b <= 'Z':
		return 52, 2
	case b >= 'a' && b <= 'z':
		return 60, 3
	case b < 128:
		return 12, 1
	case b < 192:
		return b & 1, 0
	case b < 224:
		return 2 | b&1, 0
	default:
		return 2 | b&1, 2
	}
}

func GetContextLUT(mode int) ContextLUT { return &contextTables[mode] }

func GetContext(p1, p2 byte, lut ContextLUT) byte {
	return lut[p1] | lut[256+int(p2)]
}
