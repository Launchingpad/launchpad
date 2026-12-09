package tracker

import (
	"context"
	"fmt"
	"testing"
)

func TestIsQueryTimeout(t *testing.T) {
	live := context.Background()
	if !isQueryTimeout(context.DeadlineExceeded, live) || !isQueryTimeout(fmt.Errorf("x: %w", context.DeadlineExceeded), live) {
		t.Fatal("the deadline is a timeout")
	}
	if isQueryTimeout(fmt.Errorf("boom"), live) {
		t.Fatal("another error is not a timeout")
	}
	dead, cancel := context.WithCancel(live)
	cancel()
	if isQueryTimeout(context.DeadlineExceeded, dead) {
		t.Fatal("a caller that went away is not a timeout to swallow")
	}
}
