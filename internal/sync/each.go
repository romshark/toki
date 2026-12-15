package sync

import (
	"runtime"

	"golang.org/x/sync/errgroup"
)

// Each calls fn with each index from 0 to n-1 in parallel, at most GOMAXPROCS
// at a time, and returns the error of the lowest index whose call failed.
func Each(n int, fn func(i int) error) error {
	errs := make([]error, n)
	var g errgroup.Group
	g.SetLimit(runtime.GOMAXPROCS(0))
	for i := range n {
		g.Go(func() error {
			errs[i] = fn(i)
			return nil
		})
	}
	_ = g.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
