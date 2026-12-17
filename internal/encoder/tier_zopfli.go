package encoder

import (
	"math"

	"github.com/nijaru/brotli/internal/common"
)

type zopfliNode struct {
	length              uint32
	distance            uint32
	dcode_insert_length uint32
	u                   struct {
		cost     float32
		next     uint32
		shortcut uint32
	}
}

const maxEffectiveDistanceAlphabetSize = 544

const kInfinity float32 = 1.7e38 /* ~= 2 ^ 127 */

// shortMatch records only improvements in short-code order. A start with
// the same distance cache can reuse the search, but not the command costs.
type shortMatch struct {
	distance, length, code uint
}

func shortMatches(out *[common.NumDistanceShortCodes]shortMatch, cache [4]int, data []byte, pos, mask, maxDistance, best, limit uint) int {
	a, b := cache[0], cache[1]
	distances := [common.NumDistanceShortCodes]int{
		a, b, cache[2], cache[3],
		a - 1, a + 1, a - 2, a + 2, a - 3, a + 3,
		b - 1, b + 1, b - 2, b + 2, b - 3, b + 3,
	}
	cur := pos & mask
	n := 0
	for code, d := range distances {
		if best >= limit || cur+best > mask {
			break
		}
		distance := uint(d)
		if distance-1 >= maxDistance {
			continue
		}
		prev := (pos - distance) & mask
		if prev+best > mask || data[prev+best] != data[cur+best] {
			continue
		}
		length := common.FindMatchLengthWithLimit(data[prev:], data[cur:], limit)
		if length > best {
			out[n] = shortMatch{distance, length, uint(code)}
			n++
			best = length
		}
	}
	return n
}

func initZopfliNodes(array []zopfliNode, length uint) {
	var stub zopfliNode
	var i uint
	stub.length = 1
	stub.distance = 0
	stub.dcode_insert_length = 0
	stub.u.cost = kInfinity
	for i = 0; i < length; i++ {
		array[i] = stub
	}
}

func zopfliNodeCopyLength(self *zopfliNode) uint32 {
	return self.length & 0x1FFFFFF
}

func zopfliNodeLengthCode(self *zopfliNode) uint32 {
	var modifier uint32 = self.length >> 25
	return zopfliNodeCopyLength(self) + 9 - modifier
}

func zopfliNodeCopyDistance(self *zopfliNode) uint32 {
	return self.distance
}

func zopfliNodeDistanceCode(self *zopfliNode) uint32 {
	var short_code uint32 = self.dcode_insert_length >> 27
	if short_code == 0 {
		return zopfliNodeCopyDistance(self) + common.NumDistanceShortCodes - 1
	} else {
		return short_code - 1
	}
}

func zopfliNodeCommandLength(self *zopfliNode) uint32 {
	return zopfliNodeCopyLength(self) + (self.dcode_insert_length & 0x7FFFFFF)
}

/* Histogram based cost model for zopflification. */
type zopfliCostModel struct {
	cost_cmd_               [common.NumCommandSymbols]float32
	cost_dist_              []float32
	distance_histogram_size uint32
	literal_costs_          []float32
	min_cost_cmd_           float32
	num_bytes_              uint
}

func initZopfliCostModel(
	self *zopfliCostModel,
	dist *common.DistanceParams,
	num_bytes uint,
	literalCosts *[]float32,
	costDist *[]float32,
) {
	var distance_histogram_size uint32 = dist.Alphabet_size
	if distance_histogram_size > maxEffectiveDistanceAlphabetSize {
		distance_histogram_size = maxEffectiveDistanceAlphabetSize
	}

	self.num_bytes_ = num_bytes
	for uint(cap(*literalCosts)) < num_bytes+2 {
		*literalCosts = make([]float32, num_bytes+2)
	}
	self.literal_costs_ = (*literalCosts)[:num_bytes+2]
	for uint(cap(*costDist)) < uint(dist.Alphabet_size) {
		*costDist = make([]float32, dist.Alphabet_size)
	}
	self.cost_dist_ = (*costDist)[:dist.Alphabet_size]
	self.distance_histogram_size = distance_histogram_size
}

func cleanupZopfliCostModel(self *zopfliCostModel) {
	// Buffers are reusable, no cleanup needed
}

func setCost(histogram []uint32, histogram_size uint, literal_histogram bool, cost []float32) {
	var sum uint = 0
	var missing_symbol_sum uint
	var log2sum float32
	var missing_symbol_cost float32
	var i uint
	for i = 0; i < histogram_size; i++ {
		sum += uint(histogram[i])
	}

	log2sum = float32(common.FastLog2(sum))
	missing_symbol_sum = sum
	if !literal_histogram {
		for i = 0; i < histogram_size; i++ {
			if histogram[i] == 0 {
				missing_symbol_sum++
			}
		}
	}

	missing_symbol_cost = float32(common.FastLog2(missing_symbol_sum)) + 2
	for i = 0; i < histogram_size; i++ {
		if histogram[i] == 0 {
			cost[i] = missing_symbol_cost
			continue
		}

		/* Shannon bits for this symbol. */
		cost[i] = log2sum - float32(common.FastLog2(uint(histogram[i])))

		/* Cannot be coded with less than 1 bit */
		if cost[i] < 1 {
			cost[i] = 1
		}
	}
}

func zopfliCostModelSetFromCommands(
	self *zopfliCostModel,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	commands []Command,
	last_insert_len uint,
) {
	var histogram_literal [common.NumLiteralSymbols]uint32
	var histogram_cmd [common.NumCommandSymbols]uint32
	var histogram_dist [maxEffectiveDistanceAlphabetSize]uint32
	var cost_literal [common.NumLiteralSymbols]float32
	var pos uint = position - last_insert_len
	var min_cost_cmd float32 = kInfinity
	var cost_cmd []float32 = self.cost_cmd_[:]
	var literal_costs []float32

	histogram_literal = [common.NumLiteralSymbols]uint32{}
	histogram_cmd = [common.NumCommandSymbols]uint32{}
	histogram_dist = [maxEffectiveDistanceAlphabetSize]uint32{}

	for i := range commands {
		var inslength uint = uint(commands[i].Insert_len_)
		var copylength uint = uint(CommandCopyLen(&commands[i]))
		var distcode uint = uint(commands[i].Dist_prefix_) & 0x3FF
		var cmdcode uint = uint(commands[i].Cmd_prefix_)
		var j uint

		histogram_cmd[cmdcode]++
		if cmdcode >= 128 {
			histogram_dist[distcode]++
		}

		for j = 0; j < inslength; j++ {
			histogram_literal[ringbuffer[(pos+j)&ringbuffer_mask]]++
		}

		pos += inslength + copylength
	}

	setCost(histogram_literal[:], common.NumLiteralSymbols, true, cost_literal[:])
	setCost(histogram_cmd[:], common.NumCommandSymbols, false, cost_cmd)
	setCost(histogram_dist[:], uint(self.distance_histogram_size), false, self.cost_dist_)

	for i := 0; i < common.NumCommandSymbols; i++ {
		min_cost_cmd = min(min_cost_cmd, cost_cmd[i])
	}

	self.min_cost_cmd_ = min_cost_cmd
	{
		literal_costs = self.literal_costs_
		var literal_carry float32 = 0.0
		num_bytes := int(self.num_bytes_)
		literal_costs[0] = 0.0
		for i := 0; i < num_bytes; i++ {
			literal_carry += cost_literal[ringbuffer[(position+uint(i))&ringbuffer_mask]]
			literal_costs[i+1] = literal_costs[i] + literal_carry
			literal_carry -= literal_costs[i+1] - literal_costs[i]
		}
	}
}

func zopfliCostModelSetFromLiteralCosts(
	self *zopfliCostModel,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
) {
	var literal_costs []float32 = self.literal_costs_
	var literal_carry float32 = 0.0
	var cost_dist []float32 = self.cost_dist_
	var cost_cmd []float32 = self.cost_cmd_[:]
	var num_bytes uint = self.num_bytes_
	var i uint
	common.EstimateBitCostsForLiterals(
		position,
		num_bytes,
		ringbuffer_mask,
		ringbuffer,
		literal_costs[1:],
	)
	literal_costs[0] = 0.0
	for i = 0; i < num_bytes; i++ {
		literal_carry += literal_costs[i+1]
		literal_costs[i+1] = literal_costs[i] + literal_carry
		literal_carry -= literal_costs[i+1] - literal_costs[i]
	}

	for i = 0; i < common.NumCommandSymbols; i++ {
		cost_cmd[i] = float32(common.FastLog2(uint(11 + uint32(i))))
	}

	for i = 0; uint32(i) < self.distance_histogram_size; i++ {
		cost_dist[i] = float32(common.FastLog2(uint(20 + uint32(i))))
	}

	self.min_cost_cmd_ = float32(common.FastLog2(11))
}

func zopfliCostModelGetCommandCost(self *zopfliCostModel, cmdcode uint16) float32 {
	return self.cost_cmd_[cmdcode]
}

func zopfliCostModelGetDistanceCost(self *zopfliCostModel, distcode uint) float32 {
	return self.cost_dist_[distcode]
}

func zopfliCostModelGetLiteralCosts(self *zopfliCostModel, from uint, to uint) float32 {
	return self.literal_costs_[to] - self.literal_costs_[from]
}

func zopfliCostModelGetMinCostCmd(self *zopfliCostModel) float32 {
	return self.min_cost_cmd_
}

/* REQUIRES: len >= 2, start_pos <= pos */
/* REQUIRES: cost < kInfinity, nodes[start_pos].cost < kInfinity */
/* Maintains the "ZopfliNode array invariant". */
func updateZopfliNode(
	nodes []zopfliNode,
	pos uint,
	start_pos uint,
	len uint,
	len_code uint,
	dist uint,
	short_code uint,
	cost float32,
) {
	var next *zopfliNode = &nodes[pos+len]
	next.length = uint32(len | (len+9-len_code)<<25)
	next.distance = uint32(dist)
	next.dcode_insert_length = uint32(short_code<<27 | (pos - start_pos))
	next.u.cost = cost
}

type posData struct {
	pos            uint
	distance_cache [4]int
	costdiff       float32
	cost           float32
}

/* Maintains the smallest 8 cost difference together with their positions */
type startPosQueue struct {
	q_   [8]posData
	idx_ uint
}

func initStartPosQueue(self *startPosQueue) {
	self.idx_ = 0
}

func startPosQueueSize(self *startPosQueue) uint {
	return min(self.idx_, 8)
}

func startPosQueuePush(self *startPosQueue, posdata *posData) {
	var offset uint = ^self.idx_ & 7
	self.idx_++
	var len uint = startPosQueueSize(self)
	var i uint
	var q []posData = self.q_[:]
	q[offset] = *posdata

	/* Restore the sorted order. In the list of |len| items at most |len - 1|
	   adjacent element comparisons / swaps are required. */
	for i = 1; i < len; i++ {
		if q[offset&7].costdiff > q[(offset+1)&7].costdiff {
			var tmp posData = q[offset&7]
			q[offset&7] = q[(offset+1)&7]
			q[(offset+1)&7] = tmp
		}

		offset++
	}
}

func startPosQueueAt(self *startPosQueue, k uint) *posData {
	return &self.q_[(k-self.idx_)&7]
}

/* Returns the minimum possible copy length that can improve the cost of any */
/* future position. */
func computeMinimumCopyLength(
	start_cost float32,
	nodes []zopfliNode,
	num_bytes uint,
	pos uint,
) uint {
	var min_cost float32 = start_cost
	var len uint = 2
	var next_len_bucket uint = 4
	/* Compute the minimum possible cost of reaching any future position. */

	var next_len_offset uint = 10
	for pos+len <= num_bytes && nodes[pos+len].u.cost <= min_cost {
		/* We already reached (pos + len) with no more cost than the minimum
		   possible cost of reaching anything from this pos, so there is no point in
		   looking for lengths <= len. */
		len++

		if len == next_len_offset {
			/* We reached the next copy length code bucket, so we add one more
			   extra bit to the minimum cost. */
			min_cost += 1.0

			next_len_offset += next_len_bucket
			next_len_bucket *= 2
		}
	}

	return uint(len)
}

/*
REQUIRES: nodes[pos].cost < kInfinity

	REQUIRES: nodes[0..pos] satisfies that "ZopfliNode array invariant".
*/
func computeDistanceShortcut(
	block_start uint,
	pos uint,
	max_backward_limit uint,
	gap uint,
	nodes []zopfliNode,
) uint32 {
	var clen uint = uint(zopfliNodeCopyLength(&nodes[pos]))
	var ilen uint = uint(nodes[pos].dcode_insert_length & 0x7FFFFFF)
	var dist uint = uint(zopfliNodeCopyDistance(&nodes[pos]))

	/* Since |block_start + pos| is the end position of the command, the copy part
	   starts from |block_start + pos - clen|. Distances that are greater than
	   this or greater than |max_backward_limit| + |gap| are static dictionary
	   references, and do not update the last distances.
	   Also distance code 0 (last distance) does not update the last distances. */
	if pos == 0 {
		return 0
	} else if dist+clen <= block_start+pos+gap && dist <= max_backward_limit+gap && zopfliNodeDistanceCode(&nodes[pos]) > 0 {
		return uint32(pos)
	} else {
		return nodes[pos-clen-ilen].u.shortcut
	}
}

/*
Fills in dist_cache[0..3] with the last four distances (as defined by

	Section 4. of the Spec) that would be used at (block_start + pos) if we
	used the shortest path of commands from block_start, computed from
	nodes[0..pos]. The last four distances at block_start are in
	starting_dist_cache[0..3].
	REQUIRES: nodes[pos].cost < kInfinity
	REQUIRES: nodes[0..pos] satisfies that "ZopfliNode array invariant".
*/
func computeDistanceCache(
	pos uint,
	starting_dist_cache []int,
	nodes []zopfliNode,
	dist_cache []int,
) {
	var idx int = 0
	var p uint = uint(nodes[pos].u.shortcut)
	for idx < 4 && p > 0 {
		var ilen uint = uint(nodes[p].dcode_insert_length & 0x7FFFFFF)
		var clen uint = uint(zopfliNodeCopyLength(&nodes[p]))
		var dist uint = uint(zopfliNodeCopyDistance(&nodes[p]))
		dist_cache[idx] = int(dist)
		idx++

		/* Because of prerequisite, p >= clen + ilen >= 2. */
		p = uint(nodes[p-clen-ilen].u.shortcut)
	}

	for ; idx < 4; idx++ {
		dist_cache[idx] = starting_dist_cache[0]
		starting_dist_cache = starting_dist_cache[1:]
	}
}

/*
Maintains "ZopfliNode array invariant" and pushes node to the queue, if it

	is eligible.
*/
func evaluateNode(
	block_start uint,
	pos uint,
	max_backward_limit uint,
	gap uint,
	starting_dist_cache []int,
	model *zopfliCostModel,
	queue *startPosQueue,
	nodes []zopfliNode,
) {
	/* Save cost, because ComputeDistanceCache invalidates it. */
	var node_cost float32 = nodes[pos].u.cost
	nodes[pos].u.shortcut = computeDistanceShortcut(
		block_start,
		pos,
		max_backward_limit,
		gap,
		nodes,
	)
	if node_cost <= zopfliCostModelGetLiteralCosts(model, 0, pos) {
		var posdata posData
		posdata.pos = pos
		posdata.cost = node_cost
		posdata.costdiff = node_cost - zopfliCostModelGetLiteralCosts(model, 0, pos)
		computeDistanceCache(pos, starting_dist_cache, nodes, posdata.distance_cache[:])
		startPosQueuePush(queue, &posdata)
	}
}

// Normal distances never use an implicit last-distance command. Index
// directly by the two length codes instead of recombining them per edge.
var explicitCommands = func() [24][24]uint16 {
	var table [24][24]uint16
	for i := range table {
		for j := range table[i] {
			table[i][j] = CombineLengthCodes(uint16(i), uint16(j), false)
		}
	}
	return table
}()

// updateNodes returns the longest copy that improved a destination cost.
func updateNodes(
	num_bytes uint,
	block_start uint,
	pos uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	params *common.EncoderParams,
	max_backward_limit uint,
	starting_dist_cache []int,
	matches []BackwardMatch,
	model *zopfliCostModel,
	queue *startPosQueue,
	nodes []zopfliNode,
) uint {
	var cur_ix uint = block_start + pos
	var max_distance uint = min(cur_ix, max_backward_limit)
	var max_len uint = num_bytes - pos
	var max_zopfli_len uint = maxZopfliLen(params)
	var max_iters uint = maxZopfliCandidates(params)
	var min_len uint
	var result uint = 0
	var k uint
	var gap uint = 0

	evaluateNode(
		block_start,
		pos,
		max_backward_limit,
		gap,
		starting_dist_cache,
		model,
		queue,
		nodes,
	)
	{
		var posdata *posData = startPosQueueAt(queue, 0)
		var min_cost float32 = (posdata.cost + zopfliCostModelGetMinCostCmd(model) + zopfliCostModelGetLiteralCosts(model, posdata.pos, pos))
		min_len = computeMinimumCopyLength(min_cost, nodes, num_bytes, pos)
	}

	/* Go over the command starting positions in order of increasing cost
	   difference. */
	var cached [4]int
	var short [common.NumDistanceShortCodes]shortMatch
	var count int
	for k = 0; k < max_iters && k < startPosQueueSize(queue); k++ {
		var posdata *posData = startPosQueueAt(queue, k)
		var start uint = posdata.pos
		var inscode uint16 = GetInsertLengthCode(pos - start)
		var start_costdiff float32 = posdata.costdiff
		var base_cost float32 = start_costdiff + float32(GetInsertExtra(inscode)) + zopfliCostModelGetLiteralCosts(model, 0, pos)
		if k == 0 || cached != posdata.distance_cache {
			cached = posdata.distance_cache
			count = shortMatches(&short, cached, ringbuffer, cur_ix, ringbuffer_mask, max_distance, min_len-1, max_len)
		}
		next := min_len
		for _, match := range short[:count] {
			distCost := base_cost + zopfliCostModelGetDistanceCost(model, match.code)
			for next <= match.length {
				copycode := GetCopyLengthCode(next)
				cmdcode := CombineLengthCodes(inscode, copycode, match.code == 0)
				tmp := distCost
				if cmdcode < 128 {
					tmp = base_cost
				}
				cost := tmp + float32(GetCopyExtra(copycode)) + zopfliCostModelGetCommandCost(model, cmdcode)
				// Lengths in one prefix bucket have identical cost. Relax
				// every destination but price the bucket only once.
				end := min(match.length, uint(GetCopyBase(copycode))+(1<<GetCopyExtra(copycode))-1)
				for ; next <= end; next++ {
					if cost < nodes[pos+next].u.cost {
						updateZopfliNode(nodes, pos, start, next, next, match.distance, match.code+1, cost)
						result = max(result, next)
					}
				}
			}
		}

		/* At higher iterations look only for new last distance matches, since
		   looking only for new command start positions with the same distances
		   does not help much. */
		if k >= 2 {
			continue
		}
		next = min_len
		for _, match := range matches {
			length := BackwardMatchLength(match)
			if length < next {
				continue
			}
			dist := uint(match.Distance)
			dictionary := dist > max_distance
			if dictionary && (dist > params.Dist.Max_distance || length > max_len) {
				continue
			}

			var symbol uint16
			var extra uint32
			common.PrefixEncodeCopyDistance(dist+common.NumDistanceShortCodes-1,
				uint(params.Dist.Num_direct_distance_codes), uint(params.Dist.Distance_postfix_bits),
				&symbol, &extra)
			distCost := base_cost + float32(symbol>>10) + zopfliCostModelGetDistanceCost(model, uint(symbol&0x3ff))

			// A dictionary transform can change the length encoded in
			// the command. Only its full output is a legal destination.
			if dictionary || length > max_zopfli_len {
				next = length
			}
			for ; next <= length; next++ {
				encoded := next
				if dictionary {
					encoded = BackwardMatchLengthCode(match)
				}
				copyCode := GetCopyLengthCode(encoded)
				command := explicitCommands[inscode][copyCode]
				cost := distCost + float32(GetCopyExtra(copyCode)) + zopfliCostModelGetCommandCost(model, command)
				if cost < nodes[pos+next].u.cost {
					updateZopfliNode(nodes, pos, start, next, encoded, dist, 0, cost)
					result = max(result, next)
				}
			}
		}
	}

	return result
}

func computeShortestPathFromNodes(num_bytes uint, nodes []zopfliNode) uint {
	var index uint = num_bytes
	var num_commands uint = 0
	for nodes[index].dcode_insert_length&0x7FFFFFF == 0 && nodes[index].length == 1 {
		index--
	}
	nodes[index].u.next = math.MaxUint32
	for index != 0 {
		var len uint = uint(zopfliNodeCommandLength(&nodes[index]))
		index -= uint(len)
		nodes[index].u.next = uint32(len)
		num_commands++
	}

	return num_commands
}

/* REQUIRES: nodes != NULL and len(nodes) >= num_bytes + 1 */
func zopfliCreateCommands(
	num_bytes uint,
	block_start uint,
	nodes []zopfliNode,
	dist_cache []int,
	last_insert_len *uint,
	params *common.EncoderParams,
	commands *[]Command,
	num_literals *uint,
) {
	var max_backward_limit uint = common.MaxBackwardLimit(params.Lgwin)
	var pos uint = 0
	var offset uint32 = nodes[0].u.next
	var i uint
	var gap uint = 0
	for i = 0; offset != math.MaxUint32; i++ {
		var next *zopfliNode = &nodes[uint32(pos)+offset]
		var copy_length uint = uint(zopfliNodeCopyLength(next))
		var insert_length uint = uint(next.dcode_insert_length & 0x7FFFFFF)
		pos += insert_length
		offset = next.u.next
		if i == 0 {
			insert_length += *last_insert_len
			*last_insert_len = 0
		}
		var distance uint = uint(zopfliNodeCopyDistance(next))
		var len_code uint = uint(zopfliNodeLengthCode(next))
		var max_distance uint = min(block_start+pos, max_backward_limit)
		var is_dictionary bool = (distance > max_distance+gap)
		{
			var dist_code uint = uint(zopfliNodeDistanceCode(next))
			*commands = append(
				*commands,
				MakeCommand(
					&params.Dist,
					insert_length,
					copy_length,
					int(len_code)-int(copy_length),
					dist_code,
				),
			)

			if !is_dictionary && dist_code > 0 {
				dist_cache[3] = dist_cache[2]
				dist_cache[2] = dist_cache[1]
				dist_cache[1] = dist_cache[0]
				dist_cache[0] = int(distance)
			}
		}

		*num_literals += insert_length
		pos += copy_length
	}

	*last_insert_len += num_bytes - pos
}

func zopfliIterate(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	params *common.EncoderParams,
	gap uint,
	dist_cache []int,
	model *zopfliCostModel,
	num_matches []byte,
	matches []BackwardMatch,
	nodes []zopfliNode,
) uint {
	var max_backward_limit uint = common.MaxBackwardLimit(params.Lgwin)
	var max_zopfli_len uint = maxZopfliLen(params)
	var queue startPosQueue
	var cur_match_pos uint = 0
	var i uint
	nodes[0].length = 0
	nodes[0].u.cost = 0
	initStartPosQueue(&queue)
	for i = 0; i+3 < num_bytes; i++ {
		var skip uint = updateNodes(num_bytes, position, i, ringbuffer, ringbuffer_mask, params, max_backward_limit, dist_cache, matches[cur_match_pos:][:num_matches[i]], model, &queue, nodes)
		if skip < LongCopyQuickStep {
			skip = 0
		}
		cur_match_pos += uint(num_matches[i])
		if num_matches[i] == 1 &&
			BackwardMatchLength(matches[cur_match_pos-1]) > max_zopfli_len {
			skip = max(BackwardMatchLength(matches[cur_match_pos-1]), skip)
		}

		if skip > 1 {
			skip--
			for skip != 0 {
				i++
				if i+3 >= num_bytes {
					break
				}
				evaluateNode(position, i, max_backward_limit, gap, dist_cache, model, &queue, nodes)
				cur_match_pos += uint(num_matches[i])
				skip--
			}
		}
	}

	return computeShortestPathFromNodes(num_bytes, nodes)
}

/*
Computes the shortest path of commands from position to at most

	position + num_bytes.

	On return, path->size() is the number of commands found and path[i] is the
	length of the i-th command (copy length plus insert length).
	Note that the sum of the lengths of all commands can be less than num_bytes.

	On return, the nodes[0..num_bytes] array will have the following
	"ZopfliNode array invariant":
	For each i in [1..num_bytes], if nodes[i].cost < kInfinity, then
	  (1) nodes[i].copy_length() >= 2
	  (2) nodes[i].command_length() <= i and
	  (3) nodes[i - nodes[i].command_length()].cost < kInfinity

REQUIRES: nodes != nil and len(nodes) >= num_bytes + 1
*/
func zopfliComputeShortestPath(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	params *common.EncoderParams,
	dist_cache []int,
	handle *H10,
	nodes []zopfliNode,
	literalCosts *[]float32,
	costDist *[]float32,
) uint {
	var max_backward_limit uint = common.MaxBackwardLimit(params.Lgwin)
	var max_zopfli_len uint = maxZopfliLen(params)
	var model zopfliCostModel
	var queue startPosQueue
	var matches [2 * (MaxNumMatchesH10 + 64)]BackwardMatch
	var store_end uint
	if num_bytes >= handle.StoreLookahead() {
		store_end = position + num_bytes - handle.StoreLookahead() + 1
	} else {
		store_end = position
	}
	var i uint
	var gap uint = 0
	var lz_matches_offset uint = 0
	nodes[0].length = 0
	nodes[0].u.cost = 0
	initZopfliCostModel(&model, &params.Dist, num_bytes, literalCosts, costDist)
	zopfliCostModelSetFromLiteralCosts(&model, position, ringbuffer, ringbuffer_mask)
	initStartPosQueue(&queue)
	for i = 0; i+handle.HashTypeLength()-1 < num_bytes; i++ {
		var pos uint = position + i
		var max_distance uint = min(pos, max_backward_limit)
		var skip uint
		var num_matches uint
		num_matches = FindAllMatchesH10(
			handle,
			&params.Dictionary,
			ringbuffer,
			ringbuffer_mask,
			pos,
			num_bytes-i,
			max_distance,
			gap,
			params,
			matches[lz_matches_offset:],
		)
		if num_matches > 0 && BackwardMatchLength(matches[num_matches-1]) > max_zopfli_len {
			matches[0] = matches[num_matches-1]
			num_matches = 1
		}

		skip = updateNodes(
			num_bytes,
			position,
			i,
			ringbuffer,
			ringbuffer_mask,
			params,
			max_backward_limit,
			dist_cache,
			matches[:num_matches],
			&model,
			&queue,
			nodes,
		)
		if skip < LongCopyQuickStep {
			skip = 0
		}
		if num_matches == 1 && BackwardMatchLength(matches[0]) > max_zopfli_len {
			skip = max(BackwardMatchLength(matches[0]), skip)
		}

		if skip > 1 {
			/* Add the tail of the copy to the hasher. */
			handle.StoreRange(ringbuffer, ringbuffer_mask, pos+1, min(pos+skip, store_end))

			skip--
			for skip != 0 {
				i++
				if i+handle.HashTypeLength()-1 >= num_bytes {
					break
				}
				evaluateNode(
					position,
					i,
					max_backward_limit,
					gap,
					dist_cache,
					&model,
					&queue,
					nodes,
				)
				skip--
			}
		}
	}

	cleanupZopfliCostModel(&model)
	return computeShortestPathFromNodes(num_bytes, nodes)
}

func createZopfliBackwardReferences(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	params *common.EncoderParams,
	handle *H10,
	dist_cache []int,
	last_insert_len *uint,
	commands *[]Command,
	num_literals *uint,
	nodes *[]zopfliNode,
	literalCosts *[]float32,
	costDist *[]float32,
) {
	for uint(cap(*nodes)) < num_bytes+1 {
		*nodes = make([]zopfliNode, num_bytes+1)
	}
	nodes_slice := (*nodes)[:num_bytes+1]
	initZopfliNodes(nodes_slice, num_bytes+1)
	zopfliComputeShortestPath(
		num_bytes,
		position,
		ringbuffer,
		ringbuffer_mask,
		params,
		dist_cache,
		handle,
		nodes_slice,
		literalCosts,
		costDist,
	)
	zopfliCreateCommands(
		num_bytes,
		position,
		nodes_slice,
		dist_cache,
		last_insert_len,
		params,
		commands,
		num_literals,
	)
}

func createHqZopfliBackwardReferences(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
	params *common.EncoderParams,
	handle Handle,
	dist_cache []int,
	last_insert_len *uint,
	commands *[]Command,
	num_literals *uint,
	zNodes *[]zopfliNode,
	zMatches *[]BackwardMatch,
	zNumMatches *[]byte,
	zLiteralCosts *[]float32,
	zCostDist *[]float32,
) {
	var max_backward_limit uint = common.MaxBackwardLimit(params.Lgwin)

	// Both parsing passes read the same packed list. H10 emits at most
	// MaxNumMatchesH10 candidates per position, so each count fits in a byte.
	const _ byte = MaxNumMatchesH10
	num_matches := scratch(zNumMatches, int(num_bytes))
	matches := (*zMatches)[:0]

	var store_end uint
	if num_bytes >= handle.StoreLookahead() {
		store_end = position + num_bytes - handle.StoreLookahead() + 1
	} else {
		store_end = position
	}
	var gap uint
	h := handle.(*H10)
	for i := uint(0); i+handle.HashTypeLength()-1 < num_bytes; i++ {
		pos := position + i
		start := len(matches)
		// Start with one candidate per byte rather than four. Grow only
		// when a denser parse needs room for another complete search.
		if cap(matches)-start < MaxNumMatchesH10 {
			size := max(int(num_bytes), 2*cap(matches), start+MaxNumMatchesH10)
			next := make([]BackwardMatch, start, size)
			copy(next, matches)
			matches = next
		}
		n := FindAllMatchesH10(h, &params.Dictionary, ringbuffer, ringbuffer_mask,
			pos, num_bytes-i, min(pos, max_backward_limit), gap, params,
			matches[start:start+MaxNumMatchesH10])
		matches = matches[:start+int(n)]
		num_matches[i] = byte(n)
		if n == 0 {
			continue
		}
		longest := matches[len(matches)-1]
		length := BackwardMatchLength(longest)
		if length > MaxZopfliLenQuality11 {
			// Only the longest copy is considered at a skipped position.
			matches[start] = longest
			matches = matches[:start+1]
			num_matches[i] = 1
			handle.StoreRange(ringbuffer, ringbuffer_mask, pos+1, min(pos+length, store_end))
			clear(num_matches[i+1 : i+length])
			i += length - 1
		}
	}
	*zMatches = matches

	var model zopfliCostModel
	orig_num_literals := *num_literals
	orig_last_insert_len := *last_insert_len
	orig_dist_cache := [4]int(dist_cache[:4])
	orig_num_commands := len(*commands)
	nodes := scratch(zNodes, int(num_bytes)+1)
	initZopfliCostModel(&model, &params.Dist, num_bytes, zLiteralCosts, zCostDist)
	for i := range 2 {
		initZopfliNodes(nodes, num_bytes+1)
		if i == 0 {
			zopfliCostModelSetFromLiteralCosts(&model, position, ringbuffer, ringbuffer_mask)
		} else {
			zopfliCostModelSetFromCommands(&model, position, ringbuffer, ringbuffer_mask, (*commands)[orig_num_commands:], orig_last_insert_len)
		}

		*commands = (*commands)[:orig_num_commands]
		*num_literals = orig_num_literals
		*last_insert_len = orig_last_insert_len
		copy(dist_cache, orig_dist_cache[:4])
		zopfliIterate(
			num_bytes,
			position,
			ringbuffer,
			ringbuffer_mask,
			params,
			gap,
			dist_cache,
			&model,
			num_matches,
			matches,
			nodes,
		)
		zopfliCreateCommands(
			num_bytes,
			position,
			nodes,
			dist_cache,
			last_insert_len,
			params,
			commands,
			num_literals,
		)
	}

	cleanupZopfliCostModel(&model)
}
