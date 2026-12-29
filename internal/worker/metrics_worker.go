package worker

import (
	"context"
	"log"
	"math"
	"time"

	"base/internal/limiter"
	"base/internal/metrics"
	"base/internal/queue"
	"base/internal/store"
)

func runMetricsLoop(ctx context.Context, st store.Store, q *queue.Queue, lim *limiter.Limiter) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("metrics loop stopped")
			return
		case <-ticker.C:
			if rows, err := st.CountByPhase(ctx); err == nil {
				metrics.SetTasksByPhase("Pending", rows["Pending"])
				metrics.SetTasksByPhase("Running", rows["Running"])
				metrics.SetTasksByPhase("Succeeded", rows["Succeeded"])
				metrics.SetTasksByPhase("Failed", rows["Failed"])
				metrics.SetTasksByPhase("Cancelled", rows["Cancelled"])
			}
			if q != nil {
				if n, err := q.Len(ctx); err == nil {
					metrics.SetQueueDepth(int(n))
				}
			}
			// 阶段 B：训练任务按 phase 计数
			if rows, err := st.CountTrainingJobsByPhase(ctx); err == nil {
				for _, phase := range []string{"Pending", "Running", "Succeeded", "Failed", "Cancelled", "TimedOut"} {
					metrics.SetTrainingJobsByPhase(phase, rows[phase])
				}
			}
		}
	}
}

// runDriftSensor 数据漂移监控：每 5 分钟采样线上 prompt_length 分布，
// 与训练基线对比，超阈值告警（输入分布漂移 → 可能需要重训）
func runDriftSensor(ctx context.Context, st store.Store) {
	log.Println("drift sensor started")
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	// 训练基线（从 config 读取或首次采样建立）
	baselines := map[string]store.PromptLengthDistribution{}
	for {
		select {
		case <-ctx.Done():
			log.Println("drift sensor stopped")
			return
		case <-ticker.C:
			dists, err := st.PromptLengthDistribution(ctx, 60) // 最近 60 分钟
			if err != nil {
				log.Printf("drift sensor: %v", err)
				continue
			}
			for _, d := range dists {
				base, ok := baselines[d.Model]
				if !ok {
					// 首次采样：建立基线
					if d.SampleCount >= 100 {
						baselines[d.Model] = d
						log.Printf("drift sensor: baseline established for %s: avg=%.0f p50=%.0f p95=%.0f",
							d.Model, d.AvgLength, d.P50, d.P95)
					}
					continue
				}
				// 漂移检测：avg_length 偏离基线 > 30% 或 p95 偏离 > 50%
				deviation := math.Abs(d.AvgLength-base.AvgLength) / math.Max(base.AvgLength, 1)
				p95Deviation := math.Abs(d.P95-base.P95) / math.Max(base.P95, 1)
				if deviation > 0.30 || p95Deviation > 0.50 {
					log.Printf("WARNING: drift detected for model %s: avg %.0f→%.0f (%.0f%%), p95 %.0f→%.0f (%.0f%%) — consider retraining",
						d.Model, base.AvgLength, d.AvgLength, deviation*100,
						base.P95, d.P95, p95Deviation*100)
				}
				// 更新基线（滑动窗口，避免基线固化）
				if d.SampleCount >= 100 {
					baselines[d.Model] = d
				}
				metrics.ObserveDriftPromptLength(d.Model, d.AvgLength, base.AvgLength)
			}
		}
	}
}
