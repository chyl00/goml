package worker

import (
	"context"
	"log"
	"time"

	"base/internal/config"
	"base/internal/k8s"
	"base/internal/mapping"
	"base/internal/model"
	"base/internal/store"
	"fmt"
	"net/http"
	"strings"

	"base/internal/metrics"
	"base/internal/util"
)

// runInferenceDispatchLoop 每 2s 做双向需求收敛：PG 是期望状态真相源，
// 扫描全部推理服务，确保 CRD 存在且 spec 与 PG 一致（创建/漂移修正/无变化 no-op）。
// 这样 Update/Scale/Rollback 中 DB 已写而 CRD 下发失败的裂脑会被自动收敛，不依赖用户重试。
func runInferenceDispatchLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config) {
	log.Println("inference dispatch loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("inference dispatch loop stopped")
			return
		case <-ticker.C:
			svcs, err := st.ListInferenceServices(ctx, "", 200, 0)
			if err != nil {
				log.Printf("inference dispatch: list services: %v", err)
				continue
			}
			for _, svc := range svcs {
				// backend=external 的服务由 runInferenceExternalLoop 独立探测健康，绝不能下发 K8s CRD。
				if svc.Backend == "external" {
					continue
				}
				crdName, action, err := kc.EnsureInferenceServiceCRD(ctx, cfg.K8s.Namespace, svc.ID, mapping.InferenceCRDSpec(svc))
				if err != nil {
					log.Printf("inference dispatch %s: ensure crd: %v", svc.ID, err)
					continue
				}
				if svc.CRDName != crdName {
					if err := st.SetInferenceServiceCRD(ctx, svc.ID, crdName); err != nil {
						log.Printf("inference dispatch %s: set crd name: %v", svc.ID, err)
						continue
					}
				}
				if action != "unchanged" {
					log.Printf("inference dispatch %s: crd %s %s", svc.ID, crdName, action)
				}
			}
		}
	}
}

// runInferenceExternalLoop 无 K8s 集群模式：探测 external 推理服务健康状态并同步 PG。
// 用于纯 Docker Compose 场景（真实 vLLM 跑在宿主机 GPU 容器，平台无需 kind 集群即可纳管路由）。
func runInferenceExternalLoop(ctx context.Context, st store.Store, allowPrivateEndpoints bool) {
	log.Println("inference external reconcile loop started")
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	// 防 SSRF 探测客户端：建连时校验目标 IP（拒绝链路本地/元数据，按配置决定是否允许私网），禁重定向
	client := util.NewSafeHTTPClient(2*time.Second, allowPrivateEndpoints)
	for {
		select {
		case <-ctx.Done():
			log.Println("inference external reconcile loop stopped")
			return
		case <-ticker.C:
			svcs, err := st.ListInferenceServices(ctx, "", 200, 0)
			if err != nil {
				log.Printf("inference external reconcile: list: %v", err)
				continue
			}
			for _, svc := range svcs {
				if svc.Backend != "external" {
					continue
				}
				endpoint := strings.TrimRight(svc.Endpoint, "/")
				phase, msg := model.InferencePhaseDegraded, "endpoint is empty"
				ready, current := int32(0), int32(0)
				if endpoint != "" {
					path := svc.HealthPath
					if path == "" {
						path = "/health"
					}
					req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+path, nil)
					if reqErr == nil {
						resp, doErr := client.Do(req)
						if doErr == nil {
							resp.Body.Close()
							if resp.StatusCode < 400 {
								phase = model.InferencePhaseRunning
								msg = fmt.Sprintf("external endpoint healthy (version=%s, engine=%s)", svc.ModelVersion, svc.Engine)
								ready, current = 1, 1
							} else {
								msg = fmt.Sprintf("health check status %d", resp.StatusCode)
							}
						} else {
							msg = "health check failed: " + doErr.Error()
						}
					}
				}
				if phase != svc.Phase || ready != svc.ReadyReplicas || current != svc.CurrentReplicas || msg != svc.Message {
					if err := st.UpdateInferenceServiceStatus(ctx, svc.ID, phase, endpoint, ready, current, msg); err != nil {
						log.Printf("inference external reconcile %s: %v", svc.ID, err)
					}
				}
			}
		}
	}
}

// runInferenceReconcileLoop 每 2s 把 InferenceService CRD status 同步回 PG，并刷新副本指标
func runInferenceReconcileLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config) {
	log.Println("inference reconcile loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("inference reconcile loop stopped")
			return
		case <-ticker.C:
			crds, err := kc.ListInferenceServiceCRDs(ctx, cfg.K8s.Namespace)
			if err != nil {
				log.Printf("inference reconcile: list crds: %v", err)
				continue
			}
			for i := range crds {
				isvc := &crds[i]
				id := k8s.InferenceIDOf(isvc)
				if id == "" {
					continue
				}
				phase := isvc.Status.Phase
				if phase == "" {
					phase = model.InferencePhasePending
				}
				if err := st.UpdateInferenceServiceStatus(ctx, id, phase, isvc.Status.Endpoint,
					isvc.Status.ReadyReplicas, isvc.Status.CurrentReplicas, isvc.Status.Message); err != nil {
					log.Printf("inference reconcile %s: %v", id, err)
					continue
				}
				metrics.SetInferenceServiceReplicas(id, "ready", int(isvc.Status.ReadyReplicas))
				metrics.SetInferenceServiceReplicas(id, "current", int(isvc.Status.CurrentReplicas))
			}
		}
	}
}
