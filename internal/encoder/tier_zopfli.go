package encoder

import (
	"encoding/binary"
	"math"

	"github.com/nijaru/brotli/internal/common"
)

type zopfliNode struct {
	length              uint32
	distance            uint32
	dcode_insert_length uint32
	// Each position progresses once through three phases. Future nodes
	// hold float32 cost bits, settled nodes link to the previous distance
	// update, and traceback replaces those links with command lengths.
	// Keeping these mutually exclusive values in one word makes a node 16 B.
	state uint32
}

func (n *zopfliNode) cost() float32 { return math.Float32frombits(n.state) }

const maxEffectiveDistanceAlphabetSize = 544

const kInfinity float32 = 1.7e38 /* ~= 2 ^ 127 */

// shortMatch records only improvements in short-code order. A start with
// the same distance cache can reuse the search, but not the command costs.
type shortMatch struct {
	distance, length, code uint
}

var shortDistanceOffsets = [6]int{-1, 1, -2, 2, -3, 3}

func shortMatches(out *[common.NumDistanceShortCodes]shortMatch, cache [4]int, data []byte, pos, mask, maxDistance, best, limit uint) int {
	cur := pos & mask
	if best >= limit || cur+best > mask {
		return 0
	}
	n := 0
	probe := data[cur+best]
	for code := 0; code < 4; code++ {
		distance := uint(cache[code])
		if distance-1 >= maxDistance {
			continue
		}
		prev := (pos - distance) & mask
		if prev+best > mask || data[prev+best] != probe {
			continue
		}
		length := common.FindMatchLengthWithLimit(data[prev:], data[cur:], limit)
		if length > best {
			out[n] = shortMatch{distance, length, uint(code)}
			n++
			best = length
			if best >= limit || cur+best > mask {
				return n
			}
			probe = data[cur+best]
		}
	}
	for group := 0; group < 2; group++ {
		base := cache[group]
		p := (pos - uint(base) - 3) & mask
		if p+7 <= mask && p+7 < uint(len(data)) && !common.PairMayMatch(binary.LittleEndian.Uint64(data[p:]), data[cur], data[cur+1]) {
			continue
		}
		codeBase := uint(4 + group*6)
		for i := range 6 {
			distance := uint(base + shortDistanceOffsets[i])
			if distance-1 >= maxDistance {
				continue
			}
			prev := (pos - distance) & mask
			if prev+best > mask || data[prev+best] != probe {
				continue
			}
			length := common.FindMatchLengthWithLimit(data[prev:], data[cur:], limit)
			if length > best {
				code := codeBase + uint(i)
				out[n] = shortMatch{distance, length, code}
				n++
				best = length
				if best >= limit || cur+best > mask {
					return n
				}
				probe = data[cur+best]
			}
		}
	}
	return n
}

func initZopfliNodes(array []zopfliNode, length uint) {
	stub := zopfliNode{length: 1, state: math.Float32bits(kInfinity)}
	for i := range array[:length] {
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

// The command starts at start_pos, inserts up to pos, then copies at
// least two bytes. Only the future destination still holds a cost.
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
	next.state = math.Float32bits(cost)
}

type posData struct {
	pos            uint
	distance_cache [4]int
	costdiff       float32
	cost           float32
}

/* Maintains the smallest 8 cost difference together with their positions */
type startPosQueue struct {
	q_     [8]posData
	order_ [8]uint8
	len_   uint8
}

func initStartPosQueue(self *startPosQueue) {
	self.len_ = 0
}

func startPosQueueSize(self *startPosQueue) uint {
	return uint(self.len_)
}

func startPosQueuePush(self *startPosQueue, posdata *posData) {
	n := int(self.len_)
	slot := uint8(n)
	count := n
	if n == 8 {
		slot = self.order_[7]
		count = 7
	} else {
		self.len_ = uint8(n + 1)
	}
	self.q_[slot] = *posdata
	ins := count
	for i := 0; i < count; i++ {
		if self.q_[self.order_[i]].costdiff >= posdata.costdiff {
			ins = i
			break
		}
	}
	copy(self.order_[ins+1:count+1], self.order_[ins:count])
	self.order_[ins] = slot
}

func startPosQueueAt(self *startPosQueue, k uint) *posData {
	return &self.q_[self.order_[k]]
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
	for pos+len <= num_bytes && nodes[pos+len].cost() <= min_cost {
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

// Link to the last command that changed the distance cache. All earlier
// positions have already been settled, so their links are available.
func computeDistanceShortcut(
	block_start uint,
	pos uint,
	max_backward_limit uint,
	nodes []zopfliNode,
) uint32 {
	var clen uint = uint(zopfliNodeCopyLength(&nodes[pos]))
	var ilen uint = uint(nodes[pos].dcode_insert_length & 0x7FFFFFF)
	var dist uint = uint(zopfliNodeCopyDistance(&nodes[pos]))

	// Dictionary references and implicit last-distance copies do not
	// change the cache.
	if pos == 0 {
		return 0
	} else if dist+clen <= block_start+pos && dist <= max_backward_limit && zopfliNodeDistanceCode(&nodes[pos]) > 0 {
		return uint32(pos)
	} else {
		return nodes[pos-clen-ilen].state
	}
}

// Walk at most four links, then fill from the cache at block start.
func computeDistanceCache(
	pos uint,
	starting_dist_cache []int,
	nodes []zopfliNode,
	dist_cache []int,
) {
	var idx int = 0
	var p uint = uint(nodes[pos].state)
	for idx < 4 && p > 0 {
		var ilen uint = uint(nodes[p].dcode_insert_length & 0x7FFFFFF)
		var clen uint = uint(zopfliNodeCopyLength(&nodes[p]))
		var dist uint = uint(zopfliNodeCopyDistance(&nodes[p]))
		dist_cache[idx] = int(dist)
		idx++

		/* Because of prerequisite, p >= clen + ilen >= 2. */
		p = uint(nodes[p-clen-ilen].state)
	}

	for ; idx < 4; idx++ {
		dist_cache[idx] = starting_dist_cache[0]
		starting_dist_cache = starting_dist_cache[1:]
	}
}

// Settle this position and enqueue it if it beats an all-literal prefix.
func evaluateNode(
	block_start uint,
	pos uint,
	max_backward_limit uint,
	starting_dist_cache []int,
	model *zopfliCostModel,
	queue *startPosQueue,
	nodes []zopfliNode,
) {
	// Settling the node replaces its cost with a distance link.
	var node_cost float32 = nodes[pos].cost()
	nodes[pos].state = computeDistanceShortcut(
		block_start,
		pos,
		max_backward_limit,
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

var lastDistanceCommands = func() [24][24]uint16 {
	var table [24][24]uint16
	for i := range table {
		for j := range table[i] {
			table[i][j] = CombineLengthCodes(uint16(i), uint16(j), true)
		}
	}
	return table
}()

type copyPrefix struct {
	code, extra uint8
}

func computeCopyPrefix(n uint) copyPrefix {
	code := GetCopyLengthCode(n)
	return copyPrefix{uint8(code), uint8(GetCopyExtra(code))}
}

// The parser prices consecutive copy lengths up to its search limit.
// Cache only the length-dependent fields; command costs vary by model.
var copyPrefixes = func() [MaxZopfliLenQuality11 + 1]copyPrefix {
	var prefixes [MaxZopfliLenQuality11 + 1]copyPrefix
	for n := 2; n < len(prefixes); n++ {
		prefixes[n] = computeCopyPrefix(uint(n))
	}
	return prefixes
}()

func copyPrefixForLength(n uint) copyPrefix {
	if n < uint(len(copyPrefixes)) {
		return copyPrefixes[n]
	}
	return computeCopyPrefix(n)
}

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

	evaluateNode(
		block_start,
		pos,
		max_backward_limit,
		starting_dist_cache,
		model,
		queue,
		nodes,
	)
	position_literal_cost := zopfliCostModelGetLiteralCosts(model, 0, pos)
	{
		var posdata *posData = startPosQueueAt(queue, 0)
		var min_cost float32 = (posdata.cost + zopfliCostModelGetMinCostCmd(model) + position_literal_cost - zopfliCostModelGetLiteralCosts(model, 0, posdata.pos))
		min_len = computeMinimumCopyLength(min_cost, nodes, num_bytes, pos)
	}

	/* Go over the command starting positions in order of increasing cost
	   difference. */
	var cached [4]int
	var short [common.NumDistanceShortCodes]shortMatch
	var count int
	queue_size := startPosQueueSize(queue)
	num_direct := uint(params.Dist.Num_direct_distance_codes)
	postfix_bits := uint(params.Dist.Distance_postfix_bits)
	postfix_mask := (uint(1) << postfix_bits) - 1
	direct_limit := uint(common.NumDistanceShortCodes) + num_direct
	dist_extra_base := uint(1) << (postfix_bits + 2)
	for k = 0; k < max_iters && k < queue_size; k++ {
		var posdata *posData = startPosQueueAt(queue, k)
		var start uint = posdata.pos
		var inscode uint16 = GetInsertLengthCode(pos - start)
		var start_costdiff float32 = posdata.costdiff
		var base_cost float32 = start_costdiff + float32(GetInsertExtra(inscode)) + position_literal_cost
		if k == 0 || cached != posdata.distance_cache {
			cached = posdata.distance_cache
			count = shortMatches(&short, cached, ringbuffer, cur_ix, ringbuffer_mask, max_distance, min_len-1, max_len)
		}
		next := min_len
		for _, match := range short[:count] {
			distCost := base_cost + zopfliCostModelGetDistanceCost(model, match.code)
			row := explicitCommands[inscode][:]
			if match.code == 0 {
				row = lastDistanceCommands[inscode][:]
			}
			for next <= match.length {
				prefix := copyPrefixForLength(next)
				copycode := uint16(prefix.code)
				cmdcode := row[copycode]
				tmp := distCost
				if cmdcode < 128 {
					tmp = base_cost
				}
				copyExtra := prefix.extra
				cost := tmp + float32(copyExtra) + zopfliCostModelGetCommandCost(model, cmdcode)
				// Lengths in one prefix bucket have identical cost. Relax
				// every destination but price the bucket only once.
				end := min(match.length, uint(GetCopyBase(copycode))+(1<<copyExtra)-1)
				for ; next <= end; next++ {
					if cost < nodes[pos+next].cost() {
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

			distance_code := dist + common.NumDistanceShortCodes - 1
			var symbol uint16
			if distance_code < direct_limit {
				symbol = uint16(distance_code)
			} else {
				d := dist_extra_base + distance_code - direct_limit
				bucket := uint(common.Log2FloorNonZero(d)) - 1
				prefix := (d >> bucket) & 1
				nbits := bucket - postfix_bits
				postfix := d & postfix_mask
				symbol = uint16(nbits<<10 | (direct_limit + ((2*(nbits-1) + prefix) << postfix_bits) + postfix))
			}
			distCost := base_cost + float32(symbol>>10) + zopfliCostModelGetDistanceCost(model, uint(symbol&0x3ff))

			// A dictionary transform can change the length encoded in
			// the command. Only its full output is a legal destination.
			if dictionary {
				encoded := BackwardMatchLengthCode(match)
				copyCode := GetCopyLengthCode(encoded)
				command := explicitCommands[inscode][copyCode]
				cost := distCost + float32(GetCopyExtra(copyCode)) + zopfliCostModelGetCommandCost(model, command)
				if cost < nodes[pos+length].cost() {
					updateZopfliNode(nodes, pos, start, length, encoded, dist, 0, cost)
					result = max(result, length)
				}
				next = length + 1
				continue
			}
			startNext := next
			if length > max_zopfli_len {
				startNext = length
			}
			for n := startNext; n <= length; n++ {
				prefix := copyPrefixForLength(n)
				command := explicitCommands[inscode][prefix.code]
				cost := distCost + float32(prefix.extra) + zopfliCostModelGetCommandCost(model, command)
				if cost < nodes[pos+n].cost() {
					updateZopfliNode(nodes, pos, start, n, n, dist, 0, cost)
					result = max(result, n)
				}
			}
			next = length + 1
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
	nodes[index].state = math.MaxUint32
	for index != 0 {
		var len uint = uint(zopfliNodeCommandLength(&nodes[index]))
		index -= uint(len)
		nodes[index].state = uint32(len)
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
	var offset uint32 = nodes[0].state
	var i uint
	for i = 0; offset != math.MaxUint32; i++ {
		var next *zopfliNode = &nodes[uint32(pos)+offset]
		var copy_length uint = uint(zopfliNodeCopyLength(next))
		var insert_length uint = uint(next.dcode_insert_length & 0x7FFFFFF)
		pos += insert_length
		offset = next.state
		if i == 0 {
			insert_length += *last_insert_len
			*last_insert_len = 0
		}
		var distance uint = uint(zopfliNodeCopyDistance(next))
		var len_code uint = uint(zopfliNodeLengthCode(next))
		var max_distance uint = min(block_start+pos, max_backward_limit)
		var is_dictionary bool = (distance > max_distance)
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
	nodes[0] = zopfliNode{}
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
				evaluateNode(position, i, max_backward_limit, dist_cache, model, &queue, nodes)
				cur_match_pos += uint(num_matches[i])
				skip--
			}
		}
	}

	return computeShortestPathFromNodes(num_bytes, nodes)
}

// Q10 evaluates each match list once. Traceback replaces the distance
// links on the winning path with forward command lengths.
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
	var matches [MaxNumMatchesH10]BackwardMatch
	var store_end uint
	if num_bytes >= handle.StoreLookahead() {
		store_end = position + num_bytes - handle.StoreLookahead() + 1
	} else {
		store_end = position
	}
	var i uint
	nodes[0] = zopfliNode{}
	initZopfliCostModel(&model, &params.Dist, num_bytes, literalCosts, costDist)
	zopfliCostModelSetFromLiteralCosts(&model, position, ringbuffer, ringbuffer_mask)
	initStartPosQueue(&queue)
	for i = 0; i+handle.HashTypeLength()-1 < num_bytes; i++ {
		var pos uint = position + i
		var max_distance uint = min(pos, max_backward_limit)
		var skip uint
		num_matches := handle.FindMatches(ringbuffer, ringbuffer_mask, pos, num_bytes-i, max_distance, params, matches[:])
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
	copies := zopfliComputeShortestPath(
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
	*commands = reserveCommands(*commands, int(copies))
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
	h := handle.(*H10)
	for i := uint(0); i+handle.HashTypeLength()-1 < num_bytes; i++ {
		pos := position + i
		start := len(matches)
		// Start with one candidate per byte rather than four. Grow only
		// when a denser parse needs room for another complete search.
		if cap(matches)-start < MaxNumMatchesH10 {
			growth := max(cap(matches)/4, 1<<15)
			size := max(int(num_bytes), cap(matches)+growth, start+MaxNumMatchesH10)
			next := make([]BackwardMatch, start, size)
			copy(next, matches)
			matches = next
		}
		n := h.FindMatches(ringbuffer, ringbuffer_mask,
			pos, num_bytes-i, min(pos, max_backward_limit), params,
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
		copies := zopfliIterate(
			num_bytes,
			position,
			ringbuffer,
			ringbuffer_mask,
			params,
			dist_cache,
			&model,
			num_matches,
			matches,
			nodes,
		)
		// Leave a little room for the revised path in the second pass.
		if i == 0 {
			copies += copies / 8
		}
		*commands = reserveCommands(*commands, int(copies))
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
