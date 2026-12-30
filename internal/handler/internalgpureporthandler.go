package handler

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"base/internal/gpuinventory"
	"base/internal/svc"
)

// InternalGPUReportHandler POST /internal/gpu-report —— 宿主机 GPU 采集器上报入口。
// 仅 task/all 角色注册，使用服务间内部令牌（Authorization: Bearer <INTERNAL_RPC_TOKEN>）鉴权。
func InternalGPUReportHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writePlainError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		expected := strings.TrimSpace(svcCtx.Config.InternalRPCSecret())
		if expected == "" {
			writePlainError(w, http.StatusForbidden, "internal gpu report is not configured")
			return
		}
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="internal"`)
			writePlainError(w, http.StatusUnauthorized, "internal bearer token required")
			return
		}
		got := strings.TrimSpace(header[len(prefix):])
		if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="internal"`)
			writePlainError(w, http.StatusUnauthorized, "invalid internal bearer token")
			return
		}
		if svcCtx.GPUInventory == nil {
			writePlainError(w, http.StatusServiceUnavailable, "gpu inventory is not configured")
			return
		}
		body := http.MaxBytesReader(w, r.Body, 1<<20)
		var report gpuinventory.Report
		dec := json.NewDecoder(body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&report); err != nil {
			writePlainError(w, http.StatusBadRequest, "invalid gpu report json")
			return
		}
		if err := svcCtx.GPUInventory.Report(r.Context(), report); err != nil {
			if errors.Is(err, gpuinventory.ErrInvalidReport) {
				writePlainError(w, http.StatusUnprocessableEntity, err.Error())
				return
			}
			log.Printf("internal gpu report save failed node=%s: %v", report.NodeID, err)
			writePlainError(w, http.StatusInternalServerError, "save gpu report failed")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":     true,
			"nodeId": report.NodeID,
			"gpus":   len(report.GPUs),
		})
	}
}
