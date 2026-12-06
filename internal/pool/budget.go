package pool

import (
	"errors"
	"slices"
	"sync"

	"github.com/thumbelina-project/sevenzip/internal/util"
)

// Budget shares one byte limit and eviction order across folder pools.
type Budget struct {
	mu      sync.Mutex
	limit   uint64
	used    uint64
	closed  bool
	readers []budgetReader
}

type budgetReader struct {
	folder int
	offset int64
	cost   uint64
	reader util.SizeReadSeekCloser
}

// NewBudget creates an empty decoder pool sharing the given byte limit.
func NewBudget(limit uint64) *Budget { return &Budget{limit: limit} }

type folderPool struct {
	budget *Budget
	folder int
	cost   uint64
}

// Folder returns a view that can only reuse decoders for that folder.
func (b *Budget) Folder(folder int, cost uint64) Pooler {
	return &folderPool{budget: b, folder: folder, cost: cost}
}

// DiscardForRewind releases idle decoders that are a short distance ahead
// of a read that needs a fresh decoder. Keep positions farther ahead to
// avoid replaying a large part of a solid block on the next forward read.
func (b *Budget) DiscardForRewind(folder int, offset int64) error {
	const maxLead = 4 << 20 // Uncompressed bytes that a forward read may have to replay.
	if offset < 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	var errs []error
	b.readers = slices.DeleteFunc(b.readers, func(entry budgetReader) bool {
		if entry.folder != folder || entry.offset <= offset || entry.offset-offset > maxLead {
			return false
		}
		b.used -= entry.cost
		errs = append(errs, entry.reader.Close())
		return true
	})
	return errors.Join(errs...)
}

func (f *folderPool) Get(offset int64) (util.SizeReadSeekCloser, bool) {
	b := f.budget
	b.mu.Lock()
	defer b.mu.Unlock()

	best := -1
	for i, entry := range b.readers {
		if entry.folder == f.folder && entry.offset <= offset &&
			(best < 0 || entry.offset > b.readers[best].offset) {
			best = i
		}
	}
	if best < 0 {
		return nil, false
	}

	entry := b.readers[best]
	b.used -= entry.cost
	b.readers = slices.Delete(b.readers, best, best+1)

	return entry.reader, true
}

func (f *folderPool) Put(offset int64, reader util.SizeReadSeekCloser) (bool, error) {
	b := f.budget
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.closed || f.cost == 0 || f.cost > b.limit {
		return false, reader.Close()
	}
	for _, entry := range b.readers {
		if entry.folder == f.folder && entry.offset == offset {
			return false, reader.Close()
		}
	}

	var errs []error
	evicted := 0
	for b.used > b.limit-f.cost {
		entry := b.readers[evicted]
		b.used -= entry.cost
		errs = append(errs, entry.reader.Close())
		evicted++
	}
	b.readers = slices.Delete(b.readers, 0, evicted)
	b.readers = append(b.readers, budgetReader{f.folder, offset, f.cost, reader})
	b.used += f.cost

	return evicted != 0, errors.Join(errs...)
}

func (f *folderPool) Close() error { return f.budget.Close() }

// Close releases the shared pool and closes readers returned to it later.
func (b *Budget) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.closed = true
	var errs []error
	for _, entry := range b.readers {
		errs = append(errs, entry.reader.Close())
	}
	b.readers = nil
	b.used = 0

	return errors.Join(errs...)
}
