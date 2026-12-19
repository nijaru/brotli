package common

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// CommandPrefix describes the length fields and distance behavior of one Brotli command symbol.
type CommandPrefix struct {
	InsertLenExtraBits byte
	CopyLenExtraBits   byte
	DistanceCode       int8
	Context            byte
	InsertLenOffset    uint16
	CopyLenOffset      uint16
}

var InsertBase = [...]uint32{
	0, 1, 2, 3, 4, 5, 6, 8, 10, 14, 18, 26, 34, 50, 66, 98, 130, 194, 322, 578, 1090, 2114, 6210, 22594,
}

var InsertExtra = [...]uint32{
	0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 12, 14, 24,
}

var CopyBase = [...]uint32{
	2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 14, 18, 22, 30, 38, 54, 70, 102, 134, 198, 326, 582, 1094, 2118,
}

var CopyExtra = [...]uint32{
	0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 7, 8, 9, 10, 24,
}

// RFC 7932 section 5: each group of 64 symbols selects an 8x8
// insert/copy tile. Only the first two reuse the previous distance.
var CommandPrefixes = func() (prefixes [NumCommandSymbols]CommandPrefix) {
	tiles := [...]struct{ insert, copy int }{
		{0, 0}, {0, 8},
		{0, 0}, {0, 8}, {8, 0}, {8, 8}, {0, 16}, {16, 0}, {8, 16}, {16, 8}, {16, 16},
	}
	for symbol := range prefixes {
		tile := tiles[symbol>>6]
		i, c := tile.insert+(symbol>>3)&7, tile.copy+symbol&7
		distance := int8(-1)
		if symbol < 128 {
			distance = 0
		}
		prefixes[symbol] = CommandPrefix{
			InsertLenExtraBits: byte(InsertExtra[i]), CopyLenExtraBits: byte(CopyExtra[c]),
			DistanceCode: distance, Context: byte(min(c, 3)),
			InsertLenOffset: uint16(InsertBase[i]), CopyLenOffset: uint16(CopyBase[c]),
		}
	}
	return prefixes
}()
