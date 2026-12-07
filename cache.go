package sevenzip

import (
	"encoding/binary"

	"github.com/thumbelina-project/xz/lzma"
)

// decoderCacheCost charges the decoder's declared dictionary and space for
// input buffers, filters and range-coder state. A zero cost keeps decoders
// with unknown memory requirements out of the byte-bounded cache.
func (f *folder) decoderCacheCost() uint64 {
	// Includes native liblzma state and the compressed input buffer.
	const overhead = 256 << 10
	var cost uint64
	for _, coder := range f.coder {
		switch string(coder.id) {
		case "\x03\x01\x01": // LZMA
			if len(coder.properties) < 5 {
				return 0
			}
			// Older xz readers allocate at least the default dictionary.
			size := binary.LittleEndian.Uint32(coder.properties[1:5])
			cost += uint64(max(size, 8<<20))
		case "\x21": // LZMA2
			if len(coder.properties) != 1 {
				return 0
			}
			size, err := lzma.DecodeDictCap(coder.properties[0])
			if err != nil {
				return 0
			}
			cost += uint64(size)
		case "\x00", "\x03", "\x0a", // Copy, Delta, ARM64
			"\x03\x03\x01\x03", "\x03\x03\x01\x1b", // BCJ, BCJ2
			"\x03\x03\x02\x05", "\x03\x03\x05\x01", "\x03\x03\x08\x05": // PPC, ARM, SPARC
		default:
			return 0
		}
		cost += overhead
	}

	return cost
}
