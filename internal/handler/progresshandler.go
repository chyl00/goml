package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/domainerr"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// TaskProgressHandler GET /api/v1/tasks/:id/progress —— 实时进度流（结构化 SSE）
func TaskProgressHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)

		l := logic.NewTaskLogic(r.Context(), svcCtx)
		err := l.StreamProgress(id, func(ev types.ProgressEvent) error {
			payload, err := json.Marshal(ev)
			if err != nil {
				return err
			}
			if _, werr := w.Write([]byte("data: ")); werr != nil {
				return werr
			}
			if _, werr := w.Write(payload); werr != nil {
				return werr
			}
			if _, werr := w.Write([]byte("\n\n")); werr != nil {
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, domainerr.ErrNotFound) {
				errcode.WriteError(w, errcode.ErrNotFound, "task not found")
				return
			}
			log.Printf("stream progress %s: %v", id, err)
			errcode.WriteError(w, errcode.ErrInternal, "progress stream failed")
			return
		}
	}
}
