package common

import "unicode/utf8"

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// IsMostlyUTF8 selects the text model when more than three quarters of
// the bytes form valid UTF-8, excluding NUL. The ring mirrors its prefix
// after the wrap point, so a rune may span that boundary.
func IsMostlyUTF8(data []byte, pos, mask, length uint) bool {
	threshold := 3 * length / 4
	var valid uint
	for i := uint(0); i < length; {
		p := data[(pos+i)&mask:]
		switch {
		case p[0] == 0:
			i++
		case p[0] < utf8.RuneSelf:
			valid++
			i++
		default:
			_, n := utf8.DecodeRune(p[:min(4, length-i)])
			if n > 1 {
				valid += uint(n)
			}
			i += uint(n)
		}
		if valid > threshold {
			return true
		}
		if valid+length-i <= threshold {
			return false
		}
	}
	return false
}
