// Package gpuinventory 存储宿主机 GPU 采集器上报的节点与算力卡快照。
// 生产多进程部署时使用 Redis 共享快照（task/ide/training 均可读取同一份数据），
// 单进程/单元测试环境退回进程内存储；在线状态由上报时间与 TTL 计算，不依赖 key 过期。
package gpuinventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// DefaultTTL 是节点上报被视为在线的窗口；采集器默认每 5 秒上报一次。
	DefaultTTL = 20 * time.Second
	// retentionTTL 保留离线节点的最后快照，便于管理员页面查看离线节点最后状态。
	retentionTTL = time.Hour
	redisPrefix  = "ml:gpu:node:"
	redisIndex   = "ml:gpu:nodes"
)

// ErrInvalidReport 表示采集器上报的 JSON 字段不合法。
var ErrInvalidReport = errors.New("invalid gpu report")

// Process 是单张 GPU 上的一个计算进程。
type Process struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	MemoryMB int    `json:"memoryMb"`
}

// GPU 是单张算力卡的实时状态。Occupied 由服务端按显存/利用率阈值计算，
// 采集器无需上报，避免把仅剩少量显存的半占用卡当作完整空闲卡。
type GPU struct {
	Index             int       `json:"index"`
	UUID              string    `json:"uuid"`
	Model             string    `json:"model"`
	MemoryTotalMB     int       `json:"memoryTotalMb"`
	MemoryUsedMB      int       `json:"memoryUsedMb"`
	MemoryFreeMB      int       `json:"memoryFreeMb"`
	GPUUtilPercent    int       `json:"gpuUtilPercent"`
	MemoryUtilPercent int       `json:"memoryUtilPercent"`
	TemperatureC      int       `json:"temperatureC"`
	PowerDrawW        float64   `json:"powerDrawW"`
	PowerLimitW       float64   `json:"powerLimitW"`
	Occupied          bool      `json:"occupied"`
	Processes         []Process `json:"processes,omitempty"`
}

// Report 是节点 GPU 采集器单次上报的载荷。
type Report struct {
	NodeID        string `json:"nodeId"`
	NodeName      string `json:"nodeName,omitempty"`
	Address       string `json:"address,omitempty"`
	DriverVersion string `json:"driverVersion,omitempty"`
	CudaVersion   string `json:"cudaVersion,omitempty"`
	GPUs          []GPU  `json:"gpus"`
}

// Record 是落库/Redis 的完整记录，包含服务端接收时间。
type Record struct {
	Report     Report    `json:"report"`
	ReportedAt time.Time `json:"reportedAt"`
}

// Node 是读取时附加在线状态后的节点快照。
type Node struct {
	Report          Report
	ReportedAt      time.Time
	Online          bool
	LastSeenSeconds int64
}

// IsGPUOccupied 判定一张卡是否应视为“已占用”：有进程申请了显存或 GPU 正在工作。
// 空闲卡通常有几十 MB 的驱动/显示上下文占用（实测 18MB），不能按 used > 0 判断。
func IsGPUOccupied(g GPU) bool {
	return g.MemoryUsedMB >= 512 || g.GPUUtilPercent >= 5
}

// NormalizeReport 校验并规范化上报内容（排序 GPU、计算 Occupied、清理空白字段）。
func NormalizeReport(r *Report) error {
	if r == nil {
		return fmt.Errorf("%w: report is required", ErrInvalidReport)
	}
	r.NodeID = strings.TrimSpace(r.NodeID)
	r.NodeName = strings.TrimSpace(r.NodeName)
	r.Address = strings.TrimSpace(r.Address)
	r.DriverVersion = strings.TrimSpace(r.DriverVersion)
	r.CudaVersion = strings.TrimSpace(r.CudaVersion)
	if r.NodeID == "" || len(r.NodeID) > 64 {
		return fmt.Errorf("%w: nodeId must be 1-64 characters", ErrInvalidReport)
	}
	if len(r.GPUs) > 64 {
		return fmt.Errorf("%w: too many gpus (max 64)", ErrInvalidReport)
	}
	sort.SliceStable(r.GPUs, func(i, j int) bool { return r.GPUs[i].Index < r.GPUs[j].Index })
	seen := make(map[int]bool, len(r.GPUs))
	for i := range r.GPUs {
		g := &r.GPUs[i]
		g.UUID = strings.TrimSpace(g.UUID)
		g.Model = strings.TrimSpace(g.Model)
		if g.Index < 0 || g.Index > 63 {
			return fmt.Errorf("%w: invalid gpu index %d", ErrInvalidReport, g.Index)
		}
		if seen[g.Index] {
			return fmt.Errorf("%w: duplicate gpu index %d", ErrInvalidReport, g.Index)
		}
		seen[g.Index] = true
		if g.MemoryTotalMB <= 0 {
			return fmt.Errorf("%w: gpu %d memoryTotalMb must be > 0", ErrInvalidReport, g.Index)
		}
		if g.MemoryUsedMB < 0 || g.MemoryFreeMB < 0 {
			return fmt.Errorf("%w: gpu %d memory used/free must be >= 0", ErrInvalidReport, g.Index)
		}
		if g.MemoryUsedMB > g.MemoryTotalMB {
			g.MemoryUsedMB = g.MemoryTotalMB
		}
		if g.MemoryFreeMB > g.MemoryTotalMB {
			g.MemoryFreeMB = g.MemoryTotalMB
		}
		if g.GPUUtilPercent < 0 {
			g.GPUUtilPercent = 0
		}
		if g.GPUUtilPercent > 100 {
			g.GPUUtilPercent = 100
		}
		if g.MemoryUtilPercent < 0 {
			g.MemoryUtilPercent = 0
		}
		if g.MemoryUtilPercent > 100 {
			g.MemoryUtilPercent = 100
		}
		if g.PowerDrawW < 0 {
			g.PowerDrawW = 0
		}
		if g.PowerLimitW < 0 {
			g.PowerLimitW = 0
		}
		if len(g.Processes) > 64 {
			g.Processes = g.Processes[:64]
		}
		for j := range g.Processes {
			g.Processes[j].Name = strings.TrimSpace(g.Processes[j].Name)
			if g.Processes[j].MemoryMB < 0 {
				g.Processes[j].MemoryMB = 0
			}
		}
		sort.SliceStable(g.Processes, func(a, b int) bool {
			return g.Processes[a].MemoryMB > g.Processes[b].MemoryMB
		})
		g.Occupied = IsGPUOccupied(*g)
	}
	return nil
}

// Store 管理 GPU 节点快照；cli 非空时使用 Redis 共享存储，否则使用进程内 map。
type Store struct {
	cli *redis.Client
	ttl time.Duration

	mu  sync.RWMutex
	mem map[string]Record
}

// NewStore 创建进程内存储（单进程模式或单元测试）。
func NewStore(ttl time.Duration) *Store {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Store{ttl: ttl, mem: make(map[string]Record)}
}

// NewRedisStore 创建 Redis 共享存储；cli 为 nil 时退回进程内存储。
func NewRedisStore(cli *redis.Client, ttl time.Duration) *Store {
	if cli == nil {
		return NewStore(ttl)
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Store{cli: cli, ttl: ttl}
}

// TTL 返回在线判定窗口。
func (s *Store) TTL() time.Duration {
	if s == nil || s.ttl <= 0 {
		return DefaultTTL
	}
	return s.ttl
}

// Report 保存一次节点上报。同一个 nodeId 重复上报会覆盖旧快照。
func (s *Store) Report(ctx context.Context, report Report) error {
	if s == nil {
		return fmt.Errorf("%w: inventory store is not configured", ErrInvalidReport)
	}
	if err := NormalizeReport(&report); err != nil {
		return err
	}
	rec := Record{Report: cloneReport(report), ReportedAt: time.Now().UTC()}
	if s.cli == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.mem == nil {
			s.mem = make(map[string]Record)
		}
		s.mem[report.NodeID] = rec
		now := rec.ReportedAt
		for id, old := range s.mem {
			if now.Sub(old.ReportedAt) > retentionTTL {
				delete(s.mem, id)
			}
		}
		return nil
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal gpu report: %w", err)
	}
	key := redisPrefix + report.NodeID
	pipe := s.cli.TxPipeline()
	pipe.Set(ctx, key, payload, retentionTTL)
	pipe.SAdd(ctx, redisIndex, report.NodeID)
	pipe.Expire(ctx, redisIndex, retentionTTL)
	_, err = pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("save gpu report to redis: %w", err)
	}
	return nil
}

// Nodes 返回按 nodeId 排序的节点快照（含离线节点，用于管理员页面）。
func (s *Store) Nodes(ctx context.Context, now time.Time) ([]Node, error) {
	if s == nil {
		return []Node{}, nil
	}
	records, err := s.records(ctx, now)
	if err != nil {
		return nil, err
	}
	nodes := make([]Node, 0, len(records))
	for _, rec := range records {
		age := now.Sub(rec.ReportedAt)
		if age < 0 {
			age = 0
		}
		nodes = append(nodes, Node{
			Report:          cloneReport(rec.Report),
			ReportedAt:      rec.ReportedAt,
			Online:          age <= s.TTL(),
			LastSeenSeconds: int64(age / time.Second),
		})
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Report.NodeID < nodes[j].Report.NodeID })
	return nodes, nil
}

func (s *Store) records(ctx context.Context, now time.Time) ([]Record, error) {
	if s.cli == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		out := make([]Record, 0, len(s.mem))
		for _, rec := range s.mem {
			if now.Sub(rec.ReportedAt) > retentionTTL {
				continue
			}
			out = append(out, Record{Report: cloneReport(rec.Report), ReportedAt: rec.ReportedAt})
		}
		return out, nil
	}
	ids, err := s.cli.SMembers(ctx, redisIndex).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, fmt.Errorf("list gpu nodes: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	sort.Strings(ids)
	keys := make([]string, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, redisPrefix+id)
	}
	vals, err := s.cli.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("load gpu nodes: %w", err)
	}
	out := make([]Record, 0, len(vals))
	for _, raw := range vals {
		text, ok := raw.(string)
		if !ok || text == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal([]byte(text), &rec); err != nil {
			continue
		}
		if rec.Report.NodeID == "" || now.Sub(rec.ReportedAt) > retentionTTL {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

func cloneReport(r Report) Report {
	out := r
	out.GPUs = make([]GPU, len(r.GPUs))
	for i := range r.GPUs {
		out.GPUs[i] = r.GPUs[i]
		out.GPUs[i].Processes = append([]Process(nil), r.GPUs[i].Processes...)
	}
	return out
}
