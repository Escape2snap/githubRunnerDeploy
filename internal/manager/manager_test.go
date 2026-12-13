package manager

import (
	"strings"
	"testing"
	"time"

	"example.com/ghrd/internal/state"
)

func TestMergeLabels(t *testing.T) {
	got := mergeLabels("ghrd", "gpu", "GPU", "", "fast")
	if len(got) != 3 {
		t.Fatalf("labels = %v", got)
	}
	if got[0] != "ghrd" || got[1] != "gpu" || got[2] != "fast" {
		t.Fatalf("labels = %v", got)
	}
}

func TestSortedByNewest(t *testing.T) {
	now := time.Now()
	runners := []state.Runner{
		{Name: "a", CreatedAt: now.Add(-time.Hour)},
		{Name: "b", CreatedAt: now},
		{Name: "c", CreatedAt: now.Add(-time.Minute)},
	}
	sorted := sortedByNewest(runners)
	if sorted[0].Name != "b" || sorted[1].Name != "c" || sorted[2].Name != "a" {
		t.Fatalf("sorted = %+v", sorted)
	}
	if runners[0].Name != "a" {
		t.Fatal("input slice was reordered")
	}
}

func TestTailText(t *testing.T) {
	if got := tailText("  hello  ", 10); got != "hello" {
		t.Fatalf("tail = %q", got)
	}
	if got := tailText("abcdef", 3); got != "def" {
		t.Fatalf("tail = %q", got)
	}
}

func TestAppendCleanupError(t *testing.T) {
	err := appendCleanupError(testError("operation"), testError("cleanup"))
	if !strings.Contains(err.Error(), "operation") || !strings.Contains(err.Error(), "cleanup") {
		t.Fatalf("error = %v", err)
	}
	if appendCleanupError(testError("operation"), nil).Error() != "operation" {
		t.Fatal("nil cleanup changed error")
	}
}

type testError string

func (e testError) Error() string { return string(e) }
