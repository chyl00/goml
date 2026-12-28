package k8s

import "testing"

func TestSpecsEqual(t *testing.T) {
	a := &InferenceServiceSpec{
		ModelName: "qwen",
		Command:   []string{},
		Args:      nil,
		Resources: map[string]string{},
		Env:       nil,
		Replicas:  2,
	}
	b := &InferenceServiceSpec{
		ModelName: "qwen",
		Command:   nil,
		Args:      []string{},
		Resources: nil,
		Env:       map[string]string{},
		Replicas:  2,
	}
	if !specsEqual(a, b) {
		t.Fatal("nil 与空 command/args/resources/env 应视为等价")
	}
	b.Replicas = 3
	if specsEqual(a, b) {
		t.Fatal("replicas 变化必须判定为 spec 漂移")
	}
	b.Replicas = 2
	b.Env = map[string]string{"A": "1"}
	if specsEqual(a, b) {
		t.Fatal("env 增加键必须判定为 spec 漂移")
	}
}
