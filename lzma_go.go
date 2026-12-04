//go:build !liblzma || !cgo

package sevenzip

import (
	"github.com/thumbelina-project/sevenzip/internal/lzma"
	"github.com/thumbelina-project/sevenzip/internal/lzma2"
)

var (
	newLZMAReader  = lzma.NewReader
	newLZMA2Reader = lzma2.NewReader
)
