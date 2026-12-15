package sync

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// For calls fn with each index from 0 to n-1 in parallel, at most GOMAXPROCS at a time.
func For(n int, fn func(i int)) {
	if n == 0 {
		return
	}
	workers := min(n, runtime.GOMAXPROCS(0))
	// Each worker, the caller included, takes the next index until none is left.
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	work := func() {
		defer wg.Done()
		for {
			i := int(next.Add(1)) - 1
			if i >= n {
				return
			}
			fn(i)
		}
	}
	for range workers - 1 {
		go work()
	}
	work()
	wg.Wait()
}

// Each is like For and returns the error of the lowest index whose call failed.
func Each(n int, fn func(i int) error) error {
	errs := make([]error, n)
	For(n, func(i int) { errs[i] = fn(i) })
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
