package encoder

import "github.com/nijaru/brotli/internal/common"

// Quality thresholds.
const (
	Q0                                    = 0
	Q1                                    = 1
	QZopfli                               = 10
	QHQZopfli                             = 11
	MinQualityForBlockSplit               = 4
	MinQualityForNonzeroDistanceParams    = 4
	MinQualityForOptimizeHistograms       = 4
	MinQualityForExtensiveReferenceSearch = 5
	MinQualityForContextModeling          = 5
	MinQualityForHqContextModeling        = 7
	MinQualityForHqBlockSplitting         = 10
	MaxNumDelayedSymbols                  = 0x2FFF
	MaxQualityForStaticEntropyCodes       = 2
	MinWindowBits                         = 10
	MaxWindowBits                         = 24
	LargeMaxWindowBits                    = 30
	MinInputBlockBits                     = 16
	MaxInputBlockBits                     = 24
	MinQuality                            = 0
	MaxQuality                            = 11
	MaxZopfliLenQuality10                 = 150
	MaxZopfliLenQuality11                 = 325
	LongCopyQuickStep                     = 16384
	MaxZopfliCandidatesQ10                = 1
	MaxZopfliCandidatesQ11                = 5
	SparseSearchSpreeLow                  = 64
	SparseSearchSpreeHigh                 = 512
)

// Tier identifies the encoder strategy for a quality level.
type Tier int

const (
	TierQ0      Tier = iota // quality 0: single-pass fast
	TierQ1                  // quality 1: two-pass fast
	TierGeneric             // quality 2-9: generic metablock
	TierZopfli              // quality 10-11: zopfli optimization
)

// Plan holds stream settings that don't depend on the amount of input.
type Plan struct {
	Quality, Lgwin, Lgblock int
	Tier                    Tier
	LargeWindow             bool
}

func NewPlan(quality, lgwin int, large bool) Plan {
	quality = max(MinQuality, min(MaxQuality, quality))
	large = large && quality > MaxQualityForStaticEntropyCodes
	limit := MaxWindowBits
	if large {
		limit = LargeMaxWindowBits
	}
	lgwin = max(MinWindowBits, min(limit, lgwin))

	p := Plan{Quality: quality, Lgwin: lgwin, LargeWindow: large, Tier: TierGeneric}
	switch quality {
	case Q0:
		p.Tier = TierQ0
	case Q1:
		p.Tier = TierQ1
	case QZopfli, QHQZopfli:
		p.Tier = TierZopfli
	}
	switch {
	case quality <= Q1:
		p.Lgblock = lgwin
	case quality < MinQualityForBlockSplit:
		p.Lgblock = 14
	case quality >= 9 || (quality >= 7 && lgwin <= MaxWindowBits):
		p.Lgblock = max(MinInputBlockBits, min(18, lgwin))
	default:
		p.Lgblock = MinInputBlockBits
	}
	return p
}

// Select once the first input block supplies a size estimate. The same
// writer can need different matchers on successive streams.
func (p Plan) hasher(size uint) common.HasherParams {
	q, win := p.Quality, p.Lgwin
	wide := win > MaxWindowBits
	long := size >= 1<<20
	var h common.HasherParams
	switch {
	case p.Tier == TierZopfli:
		h.Type_ = 10
	case q == 4 && long:
		h.Type_ = 54
		if wide {
			h.Type_ = 55
		}
	case q < 5:
		h.Type_ = q
		if wide && q == 3 {
			h.Type_ = 35
		}
	case q <= 6 && !wide && win > 16 && !long:
		// One direct four-byte candidate plus 16 or 32 five-byte candidates.
		// Large streams benefit more from the deeper eight-byte table below.
		h.Type_ = phraseIndexType
		h.Block_bits = q - 1
	case q >= 7 && !wide && win > 16:
		h.Type_ = dualIndexType
		h.Bucket_bits = 15
		// Budget 8, 16 or 32 long-context probes. Larger histories
		// get one additional doubling up to the same 32-probe cap.
		h.Block_bits = q - 4
		h.Num_last_distances_to_check = 10
		if q == 9 {
			h.Num_last_distances_to_check = 16
		}
		if long && q < 9 {
			h.Block_bits++
		}
	case win <= 16:
		switch {
		case q < 7:
			h.Type_ = 40
		case q < 9:
			h.Type_ = 41
		default:
			h.Type_ = 42
		}
	default:
		h.Type_ = 5
		h.Block_bits = q - 1
		h.Bucket_bits = 15
		if long && win >= 19 {
			h.Type_, h.Hash_len = 6, 5
			if wide {
				h.Type_ = 65
			}
		} else if q < 7 {
			h.Bucket_bits = 14
		}
		switch {
		case q < 7:
			h.Num_last_distances_to_check = 4
		case q < 9:
			h.Num_last_distances_to_check = 10
		default:
			h.Num_last_distances_to_check = 16
		}
	}
	return h
}
