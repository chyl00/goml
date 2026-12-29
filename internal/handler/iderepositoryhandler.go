package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/auth"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// RepoCreateHandler POST /api/v1/workspaces/:id/repos —— 创建仓库
func RepoCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		workspaceID := pathvar.Vars(r)["id"]
		var req types.CreateRepositoryReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		repo, err := l.CreateRepo(req, workspaceID)
		if err != nil {
			WriteLogicError(w, err, "create repo failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, repo)
	}
}

// RepoListHandler GET /api/v1/workspaces/:id/repos —— 仓库列表
func RepoListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		workspaceID := pathvar.Vars(r)["id"]
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		items, err := l.ListRepos(workspaceID, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list repos failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// RepoGetHandler GET /api/v1/repos/:id —— 仓库详情
func RepoGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		repo, err := l.GetRepo(id)
		if err != nil {
			WriteLogicError(w, err, "get repo failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, repo)
	}
}

// RepoUpdateHandler PUT /api/v1/repos/:id —— 更新仓库元数据与隔离环境配置
func RepoUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		var req types.UpdateRepositoryReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		repo, err := l.UpdateRepo(id, req)
		if err != nil {
			WriteLogicError(w, err, "update repo failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, repo)
	}
}

// RepoDeleteHandler DELETE /api/v1/repos/:id —— 删除仓库
func RepoDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		if err := l.DeleteRepo(id); err != nil {
			WriteLogicError(w, err, "delete repo failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// RepoSaveFileHandler PUT /api/v1/repos/:id/files/:path —— 保存文件
func RepoSaveFileHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		repoID := vars["id"]
		filePath := vars["path"]
		var req types.SaveRepoFileReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		if err := l.SaveFile(repoID, filePath, req.Content); err != nil {
			WriteLogicError(w, err, "save file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"saved": true})
	}
}

// RepoGetFileHandler GET /api/v1/repos/:id/files/:path —— 读取文件
func RepoGetFileHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		f, err := l.GetFile(vars["id"], vars["path"])
		if err != nil {
			WriteLogicError(w, err, "get file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, f)
	}
}

// RepoListFilesHandler GET /api/v1/repos/:id/files —— 文件目录树
func RepoListFilesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		files, err := l.ListFiles(id)
		if err != nil {
			WriteLogicError(w, err, "list files failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(files))
	}
}

// RepoReadFileHandler GET /api/v1/repos/:id/file?path=a/b.py —— 读取文件（query 传路径，支持多级目录）
func RepoReadFileHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		filePath := r.URL.Query().Get("path")
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		f, err := l.GetFile(repoID, filePath)
		if err != nil {
			WriteLogicError(w, err, "get file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, f)
	}
}

// RepoSaveFileQueryHandler PUT /api/v1/repos/:id/file?path=a/b.py —— 保存/新建文件（支持多级目录）
func RepoSaveFileQueryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		filePath := r.URL.Query().Get("path")
		var req types.SaveRepoFileReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		if req.IsDir {
			clean, err := l.CreateDir(repoID, filePath)
			if err != nil {
				WriteLogicError(w, err, "create dir failed", "repo logic")
				return
			}
			errcode.WriteOK(w, http.StatusOK, map[string]any{"saved": true, "path": clean})
			return
		}
		clean, err := l.SaveFileAt(repoID, filePath, req.Content)
		if err != nil {
			WriteLogicError(w, err, "save file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"saved": true, "path": clean})
	}
}

// RepoDeleteFileQueryHandler DELETE /api/v1/repos/:id/file?path=a/b.py —— 删除文件/目录
func RepoDeleteFileQueryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		filePath := r.URL.Query().Get("path")
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		if err := l.DeleteFile(repoID, filePath); err != nil {
			WriteLogicError(w, err, "delete file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// RepoMkdirHandler POST /api/v1/repos/:id/fs/mkdir —— 新建目录
func RepoMkdirHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		var req types.CreateDirReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		clean, err := l.CreateDir(repoID, req.Path)
		if err != nil {
			WriteLogicError(w, err, "create dir failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, map[string]any{"path": clean})
	}
}

// RepoMoveHandler POST /api/v1/repos/:id/fs/move —— 重命名/移动文件或目录
func RepoMoveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		var req types.MoveRepoPathReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		from, to, err := l.MovePath(repoID, req.From, req.To)
		if err != nil {
			WriteLogicError(w, err, "move file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"from": from, "to": to})
	}
}

// RepoDeleteFileHandler DELETE /api/v1/repos/:id/files/:path —— 删除文件
func RepoDeleteFileHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		if err := l.DeleteFile(vars["id"], vars["path"]); err != nil {
			WriteLogicError(w, err, "delete file failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// CommitCreateHandler POST /api/v1/repos/:id/commits —— 创建 commit
func CommitCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		var req types.CreateCommitReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		author := ""
		if claims := auth.FromContext(r.Context()); claims != nil {
			author = claims.Subject
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		c, err := l.CreateCommit(repoID, req, author)
		if err != nil {
			WriteLogicError(w, err, "create commit failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, c)
	}
}

// CommitListHandler GET /api/v1/repos/:id/commits —— commit 历史
func CommitListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		items, err := l.ListCommits(repoID, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list commits failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// CommitGetHandler GET /api/v1/repos/:id/commits/:hash —— commit 详情（含快照）
func CommitGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		commit, err := l.GetCommit(vars["id"], vars["hash"])
		if err != nil {
			WriteLogicError(w, err, "get commit failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, commit)
	}
}

// CommitRollbackHandler POST /api/v1/repos/:id/commits/:hash/rollback —— 回滚到历史版本（追加新 commit）
func CommitRollbackHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		author := ""
		if claims := auth.FromContext(r.Context()); claims != nil {
			author = claims.Subject
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		commit, err := l.RollbackCommit(vars["id"], vars["hash"], author)
		if err != nil {
			WriteLogicError(w, err, "rollback commit failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, commit)
	}
}

// CommitDiffHandler GET /api/v1/repos/:id/commits/:hash/diff —— commit 差异对比
func CommitDiffHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		diff, err := l.GetDiff(vars["id"], vars["hash"])
		if err != nil {
			WriteLogicError(w, err, "get diff failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, diff)
	}
}

// ExperimentRunCreateHandler POST /api/v1/repos/:id/experiment-runs —— 一键触发实验运行
func ExperimentRunCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		var req types.CreateExperimentRunReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		author := ""
		if claims := auth.FromContext(r.Context()); claims != nil {
			author = claims.Subject
		}
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		run, err := l.CreateExperimentRun(repoID, req, author)
		if err != nil {
			WriteLogicError(w, err, "create experiment run failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, run)
	}
}

// ExperimentRunGetHandler GET /api/v1/repos/:id/experiment-runs/:runId —— 运行详情（含状态同步）
func ExperimentRunGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		run, err := l.GetExperimentRunByRepo(vars["id"], vars["runId"])
		if err != nil {
			WriteLogicError(w, err, "get experiment run failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, run)
	}
}

// ExperimentRunCancelHandler POST /api/v1/repos/:id/experiment-runs/:runId/cancel —— 取消运行
func ExperimentRunCancelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		run, err := l.CancelExperimentRun(vars["id"], vars["runId"])
		if err != nil {
			WriteLogicError(w, err, "cancel experiment run failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, run)
	}
}

// ExperimentRunListHandler GET /api/v1/repos/:id/experiment-runs —— 实验运行列表
func ExperimentRunListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		repoID := pathvar.Vars(r)["id"]
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewIDERepositoryLogic(r.Context(), svcCtx)
		items, err := l.ListExperimentRuns(repoID, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list experiment runs failed", "repo logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}
