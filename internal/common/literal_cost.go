package common

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// The parser models a continuation byte separately when it follows a
// leading byte, or is the third byte of a longer UTF-8 sequence.
func continuation(last, c byte) bool {
	return c >= 0xc0 || c >= 0x80 && last >= 0xe0
}

func useUTF8Contexts(pos, length, mask uint, data []byte) bool {
	var last byte
	n := 0
	for i := range length {
		c := data[(pos+i)&mask]
		if continuation(last, c) {
			n++
			if n == 25 {
				return true
			}
		}
		last = c
	}
	return false
}

func literalCost(total, count uint, bias float64) float64 {
	cost := FastLog2(total) - FastLog2(max(1, count)) + bias
	if cost < 1 {
		cost = cost*0.5 + 0.5
	}
	return cost
}

// EstimateBitCostsForLiterals prices each byte using a sliding histogram.
// Text uses a shorter window and a small startup penalty even for ASCII.
func EstimateBitCostsForLiterals(pos, length, mask uint, data []byte, cost []float32) {
	text := IsMostlyUTF8(data, pos, mask, length)
	half, bias := uint(2000), 0.029
	if text {
		half, bias = 495, 0.02905
	}
	multi := text && useUTF8Contexts(pos, length, mask, data)
	context := func(i uint) int {
		if !multi || i == 0 {
			return 0
		}
		var last byte
		if i >= 2 {
			last = data[(pos+i-2)&mask]
		}
		if continuation(last, data[(pos+i-1)&mask]) {
			return 1
		}
		return 0
	}
	var histogram [2][256]uint
	var totals [2]uint
	for i := range min(half, length) {
		ctx := context(i)
		histogram[ctx][data[(pos+i)&mask]]++
		totals[ctx]++
	}
	for i := range length {
		if i >= half {
			ctx := context(i - half)
			histogram[ctx][data[(pos+i-half)&mask]]--
			totals[ctx]--
		}
		if i+half < length {
			ctx := context(i + half)
			histogram[ctx][data[(pos+i+half)&mask]]++
			totals[ctx]++
		}
		ctx := context(i)
		price := literalCost(totals[ctx], histogram[ctx][data[(pos+i)&mask]], bias)
		if text && i < 2000 {
			price += 0.7 - float64(2000-i)/2000.0*0.35
		}
		cost[i] = float32(price)
	}
}
