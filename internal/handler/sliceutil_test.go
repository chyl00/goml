package handler

import (
	"encoding/json"
	"testing"
)

func TestNonNilSliceEncodesEmptyArray(t *testing.T) {
	var items []string
	raw, err := json.Marshal(nonNilSlice(items))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "[]" {
		t.Fatalf("expected [], got %s", raw)
	}
}

func TestNonNilSlicePreservesItems(t *testing.T) {
	items := []string{"a"}
	got := nonNilSlice(items)
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("unexpected items: %#v", got)
	}
}
