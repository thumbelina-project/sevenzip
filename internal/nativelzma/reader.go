//go:build liblzma && cgo

// Package nativelzma decodes raw 7z LZMA and LZMA2 streams with liblzma.
package nativelzma

/*
#cgo pkg-config: liblzma
#include <stdlib.h>
#include <lzma.h>

static lzma_stream* new_decoder(int lzma2, const uint8_t* properties,
		size_t property_size, uint64_t unpack_size, lzma_ret* result) {
	lzma_filter filters[2] = {
		{ .id = lzma2 ? LZMA_FILTER_LZMA2 : LZMA_FILTER_LZMA1, .options = NULL },
		{ .id = LZMA_VLI_UNKNOWN, .options = NULL },
	};
	*result = lzma_properties_decode(&filters[0], NULL, properties, property_size);
	if (*result != LZMA_OK)
		return NULL;

	if (!lzma2) {
#ifdef LZMA_FILTER_LZMA1EXT
		// 7z supplies the exact output length and may omit the end marker.
		filters[0].id = LZMA_FILTER_LZMA1EXT;
		lzma_options_lzma *options = filters[0].options;
		options->ext_flags = LZMA_LZMA1EXT_ALLOW_EOPM;
		options->ext_size_low = (uint32_t)unpack_size;
		options->ext_size_high = (uint32_t)(unpack_size >> 32);
#else
		free(filters[0].options);
		*result = LZMA_OPTIONS_ERROR;
		return NULL;
#endif
	}

	// Larger dictionaries use the Go decoder, which grows its history on demand.
	if (lzma_raw_decoder_memusage(filters) > (144ULL << 20)) {
		free(filters[0].options);
		*result = LZMA_OPTIONS_ERROR;
		return NULL;
	}
	lzma_stream *stream = malloc(sizeof(*stream));
	if (stream == NULL) {
		free(filters[0].options);
		*result = LZMA_MEM_ERROR;
		return NULL;
	}
	*stream = (lzma_stream)LZMA_STREAM_INIT;
	*result = lzma_raw_decoder(stream, filters);
	free(filters[0].options);
	if (*result != LZMA_OK) {
		lzma_end(stream);
		free(stream);
		return NULL;
	}
	return stream;
}

static lzma_ret decode(lzma_stream *stream, const uint8_t *input, size_t *in_size,
		uint8_t *output, size_t *out_size, int finish) {
	stream->next_in = input;
	stream->avail_in = *in_size;
	stream->next_out = output;
	stream->avail_out = *out_size;
	lzma_ret result = lzma_code(stream, finish ? LZMA_FINISH : LZMA_RUN);
	*in_size -= stream->avail_in;
	*out_size -= stream->avail_out;
	// C borrows the Go buffers only for this call.
	stream->next_in = NULL;
	stream->avail_in = 0;
	stream->next_out = NULL;
	stream->avail_out = 0;
	return result;
}

static void close_decoder(lzma_stream *stream) {
	lzma_end(stream);
	free(stream);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"unsafe"

	"github.com/thumbelina-project/sevenzip/internal/lzma"
	"github.com/thumbelina-project/sevenzip/internal/lzma2"
)

type decoder struct {
	stream   *C.lzma_stream
	source   io.ReadCloser
	cleanup  runtime.Cleanup
	buffer   [32 << 10]byte
	start    int
	end      int
	inputErr error
	finished bool
}

// NewLZMAReader prefers liblzma for classic LZMA streams it supports.
func NewLZMAReader(properties []byte, size uint64, readers []io.ReadCloser) (io.ReadCloser, error) {
	if len(properties) == 5 && len(readers) == 1 {
		r, err := newDecoder(0, properties, size, readers[0])
		if r != nil || err != nil {
			return r, err
		}
	}
	return lzma.NewReader(properties, size, readers)
}

// NewLZMA2Reader prefers liblzma for LZMA2 streams it supports.
func NewLZMA2Reader(properties []byte, size uint64, readers []io.ReadCloser) (io.ReadCloser, error) {
	if len(properties) == 1 && len(readers) == 1 {
		r, err := newDecoder(1, properties, size, readers[0])
		if r != nil || err != nil {
			return r, err
		}
	}
	return lzma2.NewReader(properties, size, readers)
}

// An unsupported setup leaves the source untouched for the Go backend.
func newDecoder(lzma2 C.int, properties []byte, size uint64, source io.ReadCloser) (*decoder, error) {
	var status C.lzma_ret
	stream := C.new_decoder(lzma2, bytePointer(properties), C.size_t(len(properties)), C.uint64_t(size), &status)
	if stream == nil {
		switch status {
		case C.LZMA_OPTIONS_ERROR, C.LZMA_PROG_ERROR:
			return nil, nil
		default:
			return nil, fmt.Errorf("liblzma: initialise decoder: status %d", status)
		}
	}
	r := &decoder{stream: stream, source: source}
	r.cleanup = runtime.AddCleanup(r, freeDecoder, stream)
	return r, nil
}

func bytePointer(data []byte) *C.uint8_t {
	return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(data)))
}

func freeDecoder(stream *C.lzma_stream) { C.close_decoder(stream) }

func (r *decoder) Read(out []byte) (int, error) {
	if r.stream == nil {
		return 0, fs.ErrClosed
	}
	if len(out) == 0 {
		return 0, nil
	}
	if r.finished {
		return 0, io.EOF
	}
	defer runtime.KeepAlive(r)

	for {
		if r.start == r.end && r.inputErr == nil {
			r.start = 0
			r.end, r.inputErr = r.source.Read(r.buffer[:])
			if r.end == 0 && r.inputErr == nil {
				return 0, io.ErrNoProgress
			}
		}
		if r.start == r.end && r.inputErr != nil && !errors.Is(r.inputErr, io.EOF) {
			return 0, r.inputErr
		}

		input := r.buffer[r.start:r.end]
		inSize, outSize := C.size_t(len(input)), C.size_t(len(out))
		var finish C.int
		if errors.Is(r.inputErr, io.EOF) {
			finish = 1
		}
		status := C.decode(r.stream, bytePointer(input), &inSize, bytePointer(out), &outSize, finish)
		r.start += int(inSize)
		n := int(outSize)

		switch status {
		case C.LZMA_STREAM_END:
			r.finished = true
			if n == 0 {
				return 0, io.EOF
			}
			return n, nil
		case C.LZMA_OK:
			if n != 0 {
				return n, nil
			}
			if inSize == 0 && finish == 0 {
				return 0, io.ErrNoProgress
			}
		case C.LZMA_BUF_ERROR:
			return n, io.ErrUnexpectedEOF
		default:
			return n, fmt.Errorf("liblzma: decode: status %d", status)
		}
	}
}

func (r *decoder) Close() error {
	if r.stream == nil {
		return fs.ErrClosed
	}
	r.cleanup.Stop()
	freeDecoder(r.stream)
	r.stream = nil
	return r.source.Close()
}
