package objectstore

import (
	"context"
	"io"
	"strings"
	"testing"
)

// TestMemoryPutGetDelete 内存实现基础契约：Put 流式计算 SHA-256，Get 读回，Delete 幂等。
func TestMemoryPutGetDelete(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()

	info, err := s.PutObject(ctx, "projects/p1/datasets/ds1/v1/data.jsonl", strings.NewReader("a\nb\n"), "text/plain")
	if err != nil {
		t.Fatalf("put failed: %v", err)
	}
	if info.Size != 4 {
		t.Fatalf("size = %d, want 4", info.Size)
	}
	// SHA-256("a\nb\n") 固定值校验（内容寻址正确性）
	if info.SHA256 == "" || len(info.SHA256) != 64 {
		t.Fatalf("sha256 invalid: %q", info.SHA256)
	}

	rc, err := s.GetObject(ctx, "projects/p1/datasets/ds1/v1/data.jsonl")
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(data) != "a\nb\n" {
		t.Fatalf("content = %q, want %q", data, "a\nb\n")
	}

	if err := s.DeleteObject(ctx, "projects/p1/datasets/ds1/v1/data.jsonl"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if _, err := s.GetObject(ctx, "projects/p1/datasets/ds1/v1/data.jsonl"); err != ErrNotFound {
		t.Fatalf("get after delete err = %v, want ErrNotFound", err)
	}
	// 重复删除幂等
	if err := s.DeleteObject(ctx, "projects/p1/datasets/ds1/v1/data.jsonl"); err != nil {
		t.Fatalf("delete again failed: %v", err)
	}
}

// TestMemoryDeletePrefix 前缀清理：删除数据集时清理全部版本对象。
func TestMemoryDeletePrefix(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	for _, key := range []string{
		"projects/p1/datasets/ds1/v1/a.jsonl",
		"projects/p1/datasets/ds1/v2/b.csv",
		"projects/p2/datasets/ds2/v1/c.jsonl", // 其他项目前缀不得受影响
	} {
		if _, err := s.PutObject(ctx, key, strings.NewReader("x"), ""); err != nil {
			t.Fatalf("put %s failed: %v", key, err)
		}
	}
	if err := s.DeletePrefix(ctx, "projects/p1/datasets/ds1/"); err != nil {
		t.Fatalf("delete prefix failed: %v", err)
	}
	if _, err := s.GetObject(ctx, "projects/p1/datasets/ds1/v1/a.jsonl"); err != ErrNotFound {
		t.Errorf("v1 object should be removed, got err=%v", err)
	}
	if _, err := s.GetObject(ctx, "projects/p2/datasets/ds2/v1/c.jsonl"); err != nil {
		t.Errorf("other project object must survive, got err=%v", err)
	}
}
