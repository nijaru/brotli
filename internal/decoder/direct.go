package decoder

import (
	"encoding/binary"
	"github.com/nijaru/brotli/internal/common"
)

func saveDirectState(s *Reader, pos, remaining int, val uint64, bitPos uint32, bytePos uint,
	blockLen0, blockLen1, blockLen2 uint32, distanceCode, distanceContext int,
	distRb [4]int, distRbIdx, maxDistance int,
) {
	s.pos = pos
	s.metaBlockRemainingLen = remaining
	s.br.Val = val
	s.br.BitPos = bitPos
	s.br.BytePos = bytePos
	s.blockLength[0] = blockLen0
	s.blockLength[1] = blockLen1
	s.blockLength[2] = blockLen2
	s.distanceCode = distanceCode
	s.distanceContext = distanceContext
	s.distRb = distRb
	s.distRbIdx = distRbIdx
	s.maxDistance = maxDistance
}

//go:noinline
func saveFastRight(s *Reader, pos, remaining int, val uint64, avail uint32, rem []byte,
	blockLen0, blockLen1, blockLen2 uint32, distanceCode, distanceContext int,
	distRb [4]int, distRbIdx, maxDistance int,
) {
	if avail == 0 && len(rem) > 0 {
		val = uint64(rem[0])
		avail = 8
		rem = rem[1:]
	}
	bitPos := uint32(64 - avail)
	var aligned uint64
	if bitPos < 64 {
		aligned = val << bitPos
	}
	bytePos := s.br.InputLen - uint(len(rem))
	saveDirectState(s, pos, remaining, aligned, bitPos, bytePos, blockLen0, blockLen1, blockLen2,
		distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
}

func resolveDirectShortDistance(code, idx int, rb *[4]int) (int, int, int) {
	if code == 0 {
		idx--
		return rb[idx&3], idx, 1
	}
	var doubled int = code << 1
	const indexOffset uint32 = 0xAAAFFF1B
	const valueOffset uint32 = 0xFA5FA500
	v := (idx + int(indexOffset>>uint(doubled))) & 3
	distance := rb[v]
	v = int(valueOffset>>uint(doubled)) & 3
	if doubled&3 != 0 {
		distance += v
	} else {
		distance -= v
		if distance <= 0 {
			distance = 0x7FFFFFFF
		}
	}
	return distance, idx, 0
}

// refillFast appends whole bytes until 57–64 bits are available. Call with
// avail <= 32 and at least eight input bytes. Any partial byte above avail
// stays aligned with rem[0], so the next refill ORs in the same bits.
func refillFast(val uint64, avail uint32, rem []byte) (uint64, uint32, []byte) {
	n := (64 - avail) >> 3
	val |= binary.LittleEndian.Uint64(rem) << (avail & 63)
	return val, avail + n<<3, rem[n:]
}

// processCommandsFast decodes direct block history and linear streaming ring
// segments without the generic resumable state machine. It returns handled=false
// after syncing state when the generic decoder should take over.
func processCommandsFast(s *Reader) (int, bool) {
	rSize := s.ringbufferSize
	ring := s.ringbuffer
	pos := s.pos
	if (s.state != stateCommandBegin && s.state != stateCommandInner && s.state != stateCommandPostDecodeLiterals) ||
		rSize <= 0 || pos < 0 || pos >= rSize ||
		s.metaBlockRemainingLen <= 0 ||
		s.metaBlockRemainingLen > rSize-pos ||
		s.numBlockTypes[0] == 0 || s.numBlockTypes[1] == 0 || s.numBlockTypes[2] == 0 {
		return 0, false
	}
	direct := len(ring) == rSize && pos == 0 && s.metaBlockRemainingLen == rSize
	linear := len(ring) >= rSize+int(kRingBufferWriteAheadSlack) &&
		pos+s.metaBlockRemainingLen < rSize &&
		s.rbRoundtrips == 0 && s.shouldWrapRingbuffer == 0
	if !direct && !linear {
		return 0, false
	}
	remaining := s.metaBlockRemainingLen
	val := s.br.Val
	avail := uint32(64 - s.br.BitPos)
	if avail == 0 {
		val = 0
	} else {
		val >>= s.br.BitPos & 63
	}
	// Check each phase independently. A command (up to 15+24+24 bits)
	// may need a 32-bit refill after the wide load. A literal batch needs
	// only the wide load, and a distance at most two 32-bit loads. Keep
	// the full lookahead for block switches, which also read type and length.
	const (
		literalBytes  = 8
		commandBytes  = 12
		distanceBytes = 8
		switchBytes   = 28
	)
	if s.br.InputLen-s.br.BytePos < commandBytes {
		return 0, false
	}
	rem := s.br.Input[s.br.BytePos:s.br.InputLen]
	blockLen0 := s.blockLength[0]
	blockLen1 := s.blockLength[1]
	cmdBlocks := s.numBlockTypes[1] > 1
	distanceCode := s.distanceCode
	distanceContext := s.distanceContext
	distRb := s.distRb
	distRbIdx := s.distRbIdx
	maxDistance := s.maxDistance
	postfixBits := uint32(s.distancePostfixBits) & 31
	var i int
	if s.state == stateCommandInner {
		i = s.loopCounter
		goto CommandInner
	}
	if s.state == stateCommandPostDecodeLiterals {
		goto PostLiterals
	}
CommandBegin:
	if len(rem) < commandBytes || cmdBlocks && blockLen1 == 0 {
		saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
			distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
		if len(rem) < switchBytes {
			s.state = stateCommandBegin
			s.loopCounter = 0
			return 0, false
		}
		result := s.switchBlock(0, 1)
		if result != decoderSuccess {
			return result, true
		}
		avail = 64 - s.br.BitPos
		if avail == 0 {
			val = 0
		} else {
			val = s.br.Val >> (s.br.BitPos & 63)
		}
		rem = s.br.Input[s.br.BytePos:s.br.InputLen]
		blockLen1 = s.blockLength[1]
	}
	{
		if avail <= 32 {
			val, avail, rem = refillFast(val, avail, rem)
		}
		bits := uint32(val)
		e := &s.fastCmd[bits&fastCmdMask]
		if uint32(e.total)-1 >= 32 {
			code, depth := lookupSymbol(bits, s.htreeCommand)
			val >>= uint32(depth)
			avail -= uint32(depth)
			cmd := common.CommandPrefixes[code]
			ni, nc := uint32(cmd.InsertLenExtraBits), uint32(cmd.CopyLenExtraBits)
			var ins, cpy uint32
			if ni != 0 {
				if avail < ni {
					next := uint64(binary.LittleEndian.Uint32(rem))
					val |= next << (avail & 63)
					rem = rem[4:]
					avail += 32
				}
				ins = uint32(val) & ((uint32(1) << ni) - 1)
				val >>= ni
				avail -= ni
			}
			if nc != 0 {
				if avail < nc {
					next := uint64(binary.LittleEndian.Uint32(rem))
					val |= next << (avail & 63)
					rem = rem[4:]
					avail += 32
				}
				cpy = uint32(val) & ((uint32(1) << nc) - 1)
				val >>= nc
				avail -= nc
			}
			distanceCode = int(cmd.DistanceCode)
			distanceContext = int(cmd.Context)
			i = int(cmd.InsertLenOffset) + int(ins)
			s.copyLength = int(cmd.CopyLenOffset) + int(cpy)
		} else {
			total := uint32(e.total)
			distanceCode = -int(e.flags >> 2)
			distanceContext = int(e.flags & 3)
			i = int(e.insertOffset) + int((bits>>(e.depth&31))&e.insertMask)
			s.copyLength = int(e.copyOffset) + int((bits>>(e.copyShift&31))&e.copyMask)
			val >>= total
			avail -= total
		}
	}
	if cmdBlocks {
		blockLen1--
	}
	if i == 0 {
		goto PostLiterals
	}
	remaining -= i
CommandInner:
	{
		trivial := s.trivialLiteralContext
		var p1, p2 byte
		if trivial == 0 {
			if pos >= 2 {
				p1, p2 = ring[pos-1], ring[pos-2]
			} else if s.rbRoundtrips != 0 {
				p1, p2 = ring[(pos-1)&s.ringbufferMask], ring[(pos-2)&s.ringbufferMask]
			} else if pos == 1 {
				p1 = ring[0]
			}
		}
		if i >= 2 {
			end := pos + min(i, int(blockLen0), rSize-pos)
			start := pos
			if trivial != 0 {
				table := s.literalHtree[:]
				for pos+1 < end && len(rem) >= literalBytes {
					if avail <= 32 {
						val, avail, rem = refillFast(val, avail, rem)
					}
					bits := uint32(val)
					v1, n1 := lookupSymbol(bits, table)
					v2, n2 := lookupSymbol(bits>>n1, table)
					used := n1 + n2
					ring[pos], ring[pos+1] = byte(v1), byte(v2)
					pos += 2
					for pos < end && used <= 32-15 {
						value, n := lookupSymbol(bits>>used, table)
						used += n
						ring[pos] = byte(value)
						pos++
					}
					if used == 18 && pos < end {
						entry := table[uint32(bits>>18)&huffmanTableMask]
						if entry.Bits <= huffmanTableBits {
							used += uint32(entry.Bits)
							ring[pos] = byte(entry.Value)
							pos++
						}
					}
					val >>= used
					avail -= used
				}
			} else {
				for pos+1 < end && len(rem) >= literalBytes {
					if avail <= 32 {
						val, avail, rem = refillFast(val, avail, rem)
					}
					bits := uint32(val)
					v1, n1 := lookupSymbol(bits, s.literalTable(p1, p2))
					v2, n2 := lookupSymbol(bits>>n1, s.literalTable(byte(v1), p1))
					used := n1 + n2
					p2, p1 = byte(v1), byte(v2)
					ring[pos], ring[pos+1] = p2, p1
					pos += 2
					for pos < end && used <= 32-15 {
						value, n := lookupSymbol(bits>>used, s.literalTable(p1, p2))
						used += n
						p2, p1 = p1, byte(value)
						ring[pos] = p1
						pos++
					}
					if used == 18 && pos < end {
						entry := s.literalTable(p1, p2)[uint32(bits>>18)&huffmanTableMask]
						if entry.Bits <= huffmanTableBits {
							used += uint32(entry.Bits)
							p2, p1 = p1, byte(entry.Value)
							ring[pos] = p1
							pos++
						}
					}
					val >>= used
					avail -= used
				}
			}
			i -= pos - start
			blockLen0 -= uint32(pos - start)
			if pos == rSize {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				s.state = stateCommandInnerWrite
				s.loopCounter = i
				return decoderSuccess, true
			}
		}
		for i > 0 {
			if len(rem) < literalBytes || blockLen0 == 0 {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				if len(rem) < switchBytes {
					s.state = stateCommandInner
					s.loopCounter = i
					return 0, false
				}
				result := s.switchBlock(0, 0)
				if result != decoderSuccess {
					return result, true
				}
				avail = 64 - s.br.BitPos
				if avail == 0 {
					val = 0
				} else {
					val = s.br.Val >> (s.br.BitPos & 63)
				}
				rem = s.br.Input[s.br.BytePos:s.br.InputLen]
				blockLen0 = s.blockLength[0]
				trivial = s.trivialLiteralContext
				if trivial == 0 {
					if pos >= 2 {
						p1, p2 = ring[pos-1], ring[pos-2]
					} else if s.rbRoundtrips != 0 {
						p1, p2 = ring[(pos-1)&s.ringbufferMask], ring[(pos-2)&s.ringbufferMask]
					} else if pos == 1 {
						p1 = ring[0]
					}
				}
				continue
			}
			if trivial != 0 {
				table := s.literalHtree[:]
				if avail <= 32 {
					val, avail, rem = refillFast(val, avail, rem)
				}
				value, n := lookupSymbol(uint32(val), table)
				val >>= n
				avail -= n
				ring[pos] = byte(value)
			} else {
				table := s.literalTable(p1, p2)
				if avail <= 32 {
					val, avail, rem = refillFast(val, avail, rem)
				}
				value, n := lookupSymbol(uint32(val), table)
				val >>= n
				avail -= n
				p2, p1 = p1, byte(value)
				ring[pos] = p1
			}
			blockLen0--
			i--
			pos++
			if pos == rSize {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				s.state = stateCommandInnerWrite
				s.loopCounter = i
				return decoderSuccess, true
			}
		}
	}
	if remaining <= 0 {
		saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
			distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
		s.state = stateMetablockDone
		s.loopCounter = i
		return decoderSuccess, true
	}
PostLiterals:
	if distanceCode >= 0 {
		if distanceCode != 0 {
			distanceContext = 0
		} else {
			distanceContext = 1
		}
		distRbIdx--
		distanceCode = distRb[distRbIdx&3]
	} else {
		if len(rem) < distanceBytes || s.blockLength[2] == 0 {
			saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
				distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
			if len(rem) < switchBytes {
				s.state = stateCommandPostDecodeLiterals
				return 0, false
			}
			result := s.switchBlock(0, 2)
			if result != decoderSuccess {
				return result, true
			}
			avail = 64 - s.br.BitPos
			if avail == 0 {
				val = 0
			} else {
				val = s.br.Val >> (s.br.BitPos & 63)
			}
			rem = s.br.Input[s.br.BytePos:s.br.InputLen]
		}
		if avail <= 32 {
			next := uint64(binary.LittleEndian.Uint32(rem))
			val |= next << (avail & 63)
			rem = rem[4:]
			avail += 32
		}
		bits := uint32(val)
		if table := s.fastDistByContext[distanceContext&3]; table != nil {
			e := &table[bits&huffmanTableMask]
			if e.kind != 0 {
				depth := uint32(e.depth)
				if e.kind == 1 {
					distanceCode, distRbIdx, distanceContext = resolveDirectShortDistance(int(e.value), distRbIdx, &distRb)
					val >>= depth
					avail -= depth
				} else {
					// Distance extra bits and postfix bits are bounded well
					// below the operand width; masking shift counts lets the
					// compiler emit native shifts without >=width guards.
					n := uint32(e.extraBits) & 31
					rest := (bits >> (depth & 31)) & ((uint32(1) << n) - 1)
					distanceCode = int(e.value + (rest << postfixBits))
					distanceContext = 0
					total := depth + n
					val >>= total & 63
					avail -= total
				}
				goto DistanceDecoded
			}
		}
		{
			treeIndex := s.distHtreeByContext[distanceContext&3]
			symbol, depth := lookupSymbol(bits, s.distanceHGroup.HTrees[treeIndex])
			val >>= uint32(depth)
			avail -= uint32(depth)
			if symbol < common.NumDistanceShortCodes {
				distanceCode, distRbIdx, distanceContext = resolveDirectShortDistance(int(symbol), distRbIdx, &distRb)
			} else {
				base, n := s.distancePrefix(int(symbol))
				if avail < n {
					next := uint64(binary.LittleEndian.Uint32(rem))
					val |= next << (avail & 63)
					rem = rem[4:]
					avail += 32
				}
				rest := uint32(val) & ((uint32(1) << (n & 31)) - 1)
				val >>= n & 63
				avail -= n
				distanceCode = base + int(rest<<postfixBits)
				distanceContext = 0
			}
		}
	DistanceDecoded:
		s.blockLength[2]--
	}
	if pos < s.maxBackwardDistance {
		maxDistance = pos
	} else {
		maxDistance = s.maxBackwardDistance
	}
	i = s.copyLength
	if distanceCode > maxDistance {
		if distanceCode > common.MaxAllowedDistance {
			saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
				distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
			return decoderErrorFormatDistance, true
		}
		if i >= common.MinDictionaryWordLength && i <= common.MaxDictionaryWordLength {
			address := distanceCode - maxDistance - 1
			words := s.dictionary
			offset := int(words.Offsets_by_length[i])
			shift := uint32(s.dictionary.Size_bits_by_length[i])
			maskVal := int(common.BitMask(shift))
			wordIdx := address & maskVal
			transformIdx := address >> shift
			distRbIdx += distanceContext
			offset += wordIdx * i
			if words.Data == nil {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				return decoderErrorDictionaryNotSet, true
			}
			if transformIdx < common.NumTransforms {
				word := words.Data[offset:]
				wordLen := i
				if transformIdx == 0 {
					copy(ring[pos:], word[:uint(wordLen)])
				} else {
					wordLen = transformWord(ring[pos:], word, wordLen, transformIdx)
				}
				pos += wordLen
				remaining -= wordLen
				if pos >= rSize {
					saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
						distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
					s.state = stateCommandPostWrite1
					s.loopCounter = i
					return decoderSuccess, true
				}
			} else {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				return decoderErrorFormatTransform, true
			}
		} else {
			saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
				distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
			return decoderErrorFormatDictionary, true
		}
	} else {
		distance := distanceCode
		if distance <= 0 {
			saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
				distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
			return decoderErrorFormatDistance, true
		}
		distRb[distRbIdx&3] = distance
		distRbIdx++
		remaining -= i
		if i > distance || distance > pos || pos+i >= rSize || pos+32 > len(ring) {
			n := min(i, rSize-pos)
			copyHistory(ring, pos, distance, n)
			pos += n
			i -= n
			if pos == rSize && n != 0 {
				saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
					distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
				s.state = stateCommandPostWrite2
				s.loopCounter = i
				return decoderSuccess, true
			}
		} else {
			src := pos - distance
			dst := (*[16]byte)(ring[pos : pos+16])
			from := (*[16]byte)(ring[src : src+16])
			*dst = *from
			if i > 16 {
				if i <= 32 {
					dst2 := (*[16]byte)(ring[pos+16 : pos+32])
					from2 := (*[16]byte)(ring[src+16 : src+32])
					*dst2 = *from2
				} else {
					copy(ring[pos+16:], ring[src+16:src+i])
				}
			}
			pos += i
		}
	}
	if remaining <= 0 {
		saveFastRight(s, pos, remaining, val, avail, rem, blockLen0, blockLen1, s.blockLength[2],
			distanceCode, distanceContext, distRb, distRbIdx, maxDistance)
		s.state = stateMetablockDone
		s.loopCounter = i
		return decoderSuccess, true
	}
	goto CommandBegin
}
