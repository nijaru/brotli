package decoder

import "testing"

func TestPoolableRingBufferCoversTwoMiBWindowWithSlack(t *testing.T) {
	twoMiBWithSlack := (2 << 20) + int(kRingBufferWriteAheadSlack)
	for _, tt := range []struct {
		size int
		want bool
	}{
		{0, false},
		{-1, false},
		{1024, true},
		{twoMiBWithSlack, true},
		{twoMiBWithSlack + 1, false},
	} {
		if got := poolableRingBuffer(tt.size); got != tt.want {
			t.Errorf("poolableRingBuffer(%d) = %v, want %v", tt.size, got, tt.want)
		}
	}
}
