package pool_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thumbelina-project/sevenzip/internal/pool"
)

func TestBudgetAcrossFolders(t *testing.T) {
	t.Parallel()

	budget := pool.NewBudget(100)
	first, second := budget.Folder(0, 40), budget.Folder(1, 60)
	old, early, late, other := new(readCloser), new(readCloser), new(readCloser), new(readCloser)

	_, err := first.Put(10, old)
	require.NoError(t, err)
	_, err = second.Put(10, other)
	require.NoError(t, err)

	evicted, err := first.Put(20, early)
	require.NoError(t, err)
	require.True(t, evicted)
	require.Equal(t, 1, old.closed)
	require.Zero(t, other.closed)

	_, err = first.Put(30, late)
	require.NoError(t, err)
	require.Equal(t, 1, other.closed)

	decoder, ok := first.Get(35)
	require.True(t, ok)
	require.Same(t, late, decoder)
	decoder, ok = first.Get(25)
	require.True(t, ok)
	require.Same(t, early, decoder)

	_, err = first.Put(20, early)
	require.NoError(t, err)
	duplicate := new(readCloser)
	_, err = first.Put(20, duplicate)
	require.NoError(t, err)
	require.Equal(t, 1, duplicate.closed)

	require.NoError(t, budget.Close())
	require.Equal(t, 1, early.closed)
	require.Zero(t, late.closed)
	_, err = first.Put(30, late)
	require.NoError(t, err)
	require.Equal(t, 1, late.closed)
}

func TestBudgetDisablesUnknownOrOversizedDecoders(t *testing.T) {
	t.Parallel()

	budget := pool.NewBudget(10)
	for _, cost := range []uint64{0, 11} {
		folder := budget.Folder(0, cost)
		decoder := new(readCloser)
		_, err := folder.Put(0, decoder)
		require.NoError(t, err)
		require.Equal(t, 1, decoder.closed)
		_, ok := folder.Get(0)
		require.False(t, ok)
	}
}

func TestBudgetRewindDiscardsNearbyDecoders(t *testing.T) {
	t.Parallel()

	budget := pool.NewBudget(100)
	first, second := budget.Folder(0, 20), budget.Folder(1, 20)
	earlier, near, edge, far, other := new(readCloser), new(readCloser), new(readCloser), new(readCloser), new(readCloser)
	const offset, nearby = 8 << 20, 4 << 20
	for _, entry := range []struct {
		pool    pool.Pooler
		offset  int64
		decoder *readCloser
	}{
		{first, offset - 1, earlier},
		{first, offset + 1, near},
		{first, offset + nearby, edge},
		{first, offset + nearby + 1, far},
		{second, offset + 1, other},
	} {
		evicted, err := entry.pool.Put(entry.offset, entry.decoder)
		require.NoError(t, err)
		require.False(t, evicted)
	}

	require.NoError(t, budget.DiscardForRewind(0, offset))
	require.Equal(t, 1, near.closed)
	require.Equal(t, 1, edge.closed)
	require.Zero(t, earlier.closed)
	require.Zero(t, far.closed)
	require.Zero(t, other.closed)

	// Released space is immediately available without evicting another folder.
	evicted, err := budget.Folder(2, 40).Put(0, new(readCloser))
	require.NoError(t, err)
	require.False(t, evicted)
	decoder, ok := first.Get(offset)
	require.True(t, ok)
	require.Same(t, earlier, decoder)
	decoder, ok = first.Get(offset + 2*nearby)
	require.True(t, ok)
	require.Same(t, far, decoder)

	require.NoError(t, earlier.Close())
	require.NoError(t, far.Close())
	require.NoError(t, budget.Close())
	require.Equal(t, 1, other.closed)
}
