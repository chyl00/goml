package gpuinventory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func sampleReport(nodeID string) Report {
	return Report{
		NodeID:        nodeID,
		NodeName:      "T640",
		Address:       "10.105.2.60",
		DriverVersion: "580.178.04",
		CudaVersion:   "13.0",
		GPUs: []GPU{
			{Index: 1, UUID: "gpu-1", Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
			{Index: 0, UUID: "gpu-0", Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 17749, MemoryFreeMB: 6376, Processes: []Process{{PID: 1187719, Name: "VLLM::EngineCore", MemoryMB: 17726}}},
		},
	}
}

func TestNormalizeReportSortsAndMarksOccupied(t *testing.T) {
	r := sampleReport(" t640 ")
	if err := NormalizeReport(&r); err != nil {
		t.Fatalf("NormalizeReport error: %v", err)
	}
	if r.NodeID != "t640" {
		t.Fatalf("nodeId = %q, want trimmed t640", r.NodeID)
	}
	if len(r.GPUs) != 2 || r.GPUs[0].Index != 0 || r.GPUs[1].Index != 1 {
		t.Fatalf("gpus not sorted by index: %#v", r.GPUs)
	}
	if !r.GPUs[0].Occupied {
		t.Fatalf("gpu with vllm process should be occupied: %#v", r.GPUs[0])
	}
	if r.GPUs[1].Occupied {
		t.Fatalf("idle gpu with 18MB context should be free: %#v", r.GPUs[1])
	}
}

func TestNormalizeReportRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		r    Report
	}{
		{"empty node", Report{}},
		{"no memory total", Report{NodeID: "n1", GPUs: []GPU{{Index: 0}}}},
		{"duplicate index", Report{NodeID: "n1", GPUs: []GPU{{Index: 0, MemoryTotalMB: 1}, {Index: 0, MemoryTotalMB: 1}}}},
		{"negative index", Report{NodeID: "n1", GPUs: []GPU{{Index: -1, MemoryTotalMB: 1}}}},
		{"negative used", Report{NodeID: "n1", GPUs: []GPU{{Index: 0, MemoryTotalMB: 1, MemoryUsedMB: -1}}}},
	}
	for _, tc := range cases {
		if err := NormalizeReport(&tc.r); !errors.Is(err, ErrInvalidReport) {
			t.Errorf("%s: err = %v, want ErrInvalidReport", tc.name, err)
		}
	}
}

func TestMemoryStoreOnlineWindow(t *testing.T) {
	ctx := context.Background()
	store := NewStore(20 * time.Second)
	if err := store.Report(ctx, sampleReport("t640")); err != nil {
		t.Fatalf("Report error: %v", err)
	}
	now := time.Now().UTC()
	nodes, err := store.Nodes(ctx, now)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("Nodes online: len=%d err=%v", len(nodes), err)
	}
	if !nodes[0].Online || len(nodes[0].Report.GPUs) != 2 {
		t.Fatalf("unexpected online node: %#v", nodes[0])
	}
	nodes, err = store.Nodes(ctx, now.Add(25*time.Second))
	if err != nil || len(nodes) != 1 || nodes[0].Online {
		t.Fatalf("node should be offline after TTL: %#v err=%v", nodes, err)
	}
	nodes, err = store.Nodes(ctx, now.Add(2*time.Hour))
	if err != nil || len(nodes) != 0 {
		t.Fatalf("expired retention should hide node: %#v err=%v", nodes, err)
	}
}

func TestRedisStoreSharedAcrossInstances(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer cli.Close()
	ctx := context.Background()
	writer := NewRedisStore(cli, 20*time.Second)
	if err := writer.Report(ctx, sampleReport("t640")); err != nil {
		t.Fatalf("Report error: %v", err)
	}
	reader := NewRedisStore(cli, 20*time.Second)
	nodes, err := reader.Nodes(ctx, time.Now().UTC())
	if err != nil || len(nodes) != 1 || nodes[0].Report.NodeID != "t640" || !nodes[0].Online {
		t.Fatalf("reader nodes=%#v err=%v", nodes, err)
	}
	if len(nodes[0].Report.GPUs) != 2 || !nodes[0].Report.GPUs[0].Occupied {
		t.Fatalf("redis report lost fields: %#v", nodes[0].Report.GPUs)
	}
}
