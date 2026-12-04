//go:build liblzma && cgo

package sevenzip

import "github.com/thumbelina-project/sevenzip/internal/nativelzma"

var (
	newLZMAReader  = nativelzma.NewLZMAReader
	newLZMA2Reader = nativelzma.NewLZMA2Reader
)
