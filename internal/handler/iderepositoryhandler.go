package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"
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
		if err := httpx.Parse(r, &req); err != nil {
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
		errcode.WriteOK(w, http.StatusOK, items)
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
		if err := httpx.Parse(r, &req); err != nil {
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
		errcode.WriteOK(w, http.StatusOK, files)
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
		if err := httpx.Parse(r, &req); err != nil {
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
		errcode.WriteOK(w, http.StatusOK, items)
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
		if err := httpx.Parse(r, &req); err != nil {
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
		errcode.WriteOK(w, http.StatusOK, items)
	}
}
