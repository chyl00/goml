package logic

import (
	"testing"

	"base/internal/types"
)

func TestSummarizeBatchResults(t *testing.T) {
	results := []types.BatchResult{
		{Index: 0, Status: 200},
		{Index: 1, Status: 429, Error: "quota exceeded"},
		{Index: 2, Status: 502, Error: "upstream"},
		{Index: 3, Status: 204},
	}
	completed, succeeded, failed := summarizeBatchResults(results)
	if completed != 4 || succeeded != 2 || failed != 2 {
		t.Fatalf("got completed=%d succeeded=%d failed=%d, want 4/2/2", completed, succeeded, failed)
	}
}

func TestSummarizeBatchResultsEmpty(t *testing.T) {
	completed, succeeded, failed := summarizeBatchResults(nil)
	if completed != 0 || succeeded != 0 || failed != 0 {
		t.Fatalf("got %d/%d/%d, want 0/0/0", completed, succeeded, failed)
	}
}
