package encoder

import (
	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

func maxZopfliCandidates(params *common.EncoderParams) uint {
	if params.Quality <= 10 {
		return 1
	} else {
		return 5
	}
}

func literalSpreeLengthForSparseSearch(params *common.EncoderParams) uint {
	if params.Quality < 9 {
		return 64
	} else {
		return 512
	}
}

func maxZopfliLen(params *common.EncoderParams) uint {
	if params.Quality <= 10 {
		return MaxZopfliLenQuality10
	} else {
		return MaxZopfliLenQuality11
	}
}

func maxMetablockSize(params *common.EncoderParams) uint {
	bits := min(common.ComputeRbBits(params), MaxInputBlockBits)
	return uint(1) << uint(bits)
}
