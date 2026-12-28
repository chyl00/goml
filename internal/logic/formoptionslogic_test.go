package logic

import (
	"reflect"
	"testing"
)

func TestCollectJSONKeys(t *testing.T) {
	set := newStringSet()
	collectJSONKeys(map[string]any{"accuracy": 0.9, " ": 1}, set)
	collectJSONKeys(`{"psnr":31.2,"ssim":0.9}`, set)
	collectJSONKeys([]byte(`{"lpips":0.1}`), set)
	collectJSONKeys("not-json", set)
	collectJSONKeys(nil, set)
	collectJSONKeys(123, set)

	want := []string{"accuracy", "lpips", "psnr", "ssim"}
	if got := sortedValues(set); !reflect.DeepEqual(got, want) {
		t.Fatalf("sortedValues() = %v, want %v", got, want)
	}
}

func TestSortedValuesEmpty(t *testing.T) {
	set := newStringSet()
	got := sortedValues(set)
	if got == nil || len(got) != 0 {
		t.Fatalf("sortedValues(empty) = %#v, want non-nil empty slice", got)
	}
}
