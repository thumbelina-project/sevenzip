//go:build liblzma && cgo

package nativelzma

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"testing"

	"github.com/thumbelina-project/xz/lzma"
)

type observedReader struct {
	io.Reader
	closes int
}

func (r *observedReader) Close() error {
	r.closes++
	return nil
}

func writePayload(t *testing.T, writer io.WriteCloser, err error, data []byte) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClassicLZMAEndMarkers(t *testing.T) {
	data := bytes.Repeat([]byte("solid archive member\n"), 8192)
	for _, mode := range []struct {
		name   string
		marker bool
	}{{"implicit end", false}, {"end marker", true}} {
		t.Run(mode.name, func(t *testing.T) {
			var encoded bytes.Buffer
			config := lzma.WriterConfig{DictCap: 1 << 20, Size: int64(len(data)), EOSMarker: mode.marker}
			writer, err := config.NewWriter(&encoded)
			writePayload(t, writer, err, data)
			raw := encoded.Bytes()
			source := &observedReader{Reader: bytes.NewReader(raw[lzma.HeaderLen:])}
			reader, err := NewLZMAReader(raw[:5], uint64(len(data)), []io.ReadCloser{source})
			if err != nil {
				t.Fatal(err)
			}
			checkDecoded(t, reader, source, data)
		})
	}
}

func TestLZMA2EndAndReadErrors(t *testing.T) {
	const dictSize = 1 << 20
	data := bytes.Repeat([]byte("solid archive member\n"), 8192)
	var encoded bytes.Buffer
	config := lzma.Writer2Config{DictCap: dictSize}
	writer, err := config.NewWriter2(&encoded)
	writePayload(t, writer, err, data)
	properties := []byte{lzma.EncodeDictCap(dictSize)}

	source := &observedReader{Reader: bytes.NewReader(encoded.Bytes())}
	reader, err := NewLZMA2Reader(properties, uint64(len(data)), []io.ReadCloser{source})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reader.(*decoder); !ok {
		t.Fatal("expected the native LZMA2 decoder")
	}
	checkDecoded(t, reader, source, data)

	for _, failure := range []error{io.EOF, context.Canceled} {
		source := io.NopCloser(io.MultiReader(
			bytes.NewReader(encoded.Bytes()[:encoded.Len()/2]),
			errorReader{failure},
		))
		reader, err := NewLZMA2Reader(properties, uint64(len(data)), []io.ReadCloser{source})
		if err != nil {
			t.Fatal(err)
		}
		_, readErr := io.ReadAll(reader)
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		want := failure
		if failure == io.EOF {
			want = io.ErrUnexpectedEOF
		}
		if !errors.Is(readErr, want) {
			t.Fatalf("read failure: %v, want %v", readErr, want)
		}
	}
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

func checkDecoded(t *testing.T, reader io.ReadCloser, source *observedReader, want []byte) {
	t.Helper()
	data, readErr := io.ReadAll(reader)
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if readErr != nil || !bytes.Equal(data, want) {
		t.Fatalf("decoded %d of %d bytes: %v", len(data), len(want), readErr)
	}
	if source.closes != 1 {
		t.Fatalf("closed input %d times", source.closes)
	}
	if _, ok := reader.(*decoder); ok {
		if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, fs.ErrClosed) {
			t.Fatalf("read after close: %v", err)
		}
	}
}
