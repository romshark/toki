package sync

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFor(t *testing.T) {
	var calls [100]atomic.Int32
	For(len(calls), func(i int) { calls[i].Add(1) })
	for i := range calls {
		require.Equal(t, int32(1), calls[i].Load(), i)
	}
	For(0, func(int) { t.Fatal("called") })
}

func TestEach(t *testing.T) {
	var calls [100]atomic.Int32
	require.NoError(t, Each(len(calls), func(i int) error {
		calls[i].Add(1)
		return nil
	}))
	for i := range calls {
		require.Equal(t, int32(1), calls[i].Load(), i)
	}

	errLow, errHigh := errors.New("low"), errors.New("high")
	err := Each(100, func(i int) error {
		switch i {
		case 30:
			return errLow
		case 70:
			return errHigh
		}
		return nil
	})
	require.ErrorIs(t, err, errLow)
}
