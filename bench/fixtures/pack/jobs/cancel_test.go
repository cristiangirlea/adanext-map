package jobs

import "testing"

func TestCancellation(t *testing.T) {
	q := Quota{"demo": true}
	q.Cancel("demo")
	if len(q) != 0 {
		t.Fatalf("active jobs after cancellation: got %d, want 0", len(q))
	}
}
