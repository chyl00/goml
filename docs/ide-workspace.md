# 在线 IDE 代码工作空间模块使用说明

> 版本：0.6.0+ · 适用读者：研究生 / 算法工程师（无需开发背景）

本模块提供完整的在线 IDE 体验：代码编辑、版本管理、仓库隔离、实验运行、AI 辅助。

---

## 模块总览

| 子模块 | 核心能力 | 对标 |
|---|---|---|
| 工作空间 | 用户创建多个独立工作空间 | GitHub Codespaces |
| 代码仓库 | 每空间多仓库，完全项目隔离 | GitHub Repo |
| 文件系统 | 文件读写/目录树 | VS Code Explorer |
| 版本控制 | commit 快照、历史回溯、差异对比 | Git |
| 实验运行 | 一键触发训练/推理，自定义权重/参数/环境 | SageMaker Studio |
| AI 辅助 | 代码补全、错误修复、逻辑生成 | Copilot / Cursor |

---

## 快速开始

### 1. 创建工作空间

```bash
curl -X POST http://localhost:8080/api/v1/workspaces \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"ws-001","name":"my-lab","description":"我的实验空间"}'
```

### 2. 创建代码仓库

```bash
curl -X POST http://localhost:8080/api/v1/workspaces/ws-001/repos \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"id":"repo-001","name":"train-project","language":"python","config":{"framework":"pytorch"}}'
```

### 3. 编写代码

```bash
# 保存文件
curl -X PUT http://localhost:8080/api/v1/repos/repo-001/files/train.py \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"content":"import torch\nmodel = torch.nn.Linear(10, 2)\n"}'

# 查看文件目录树
curl http://localhost:8080/api/v1/repos/repo-001/files
```

### 4. 提交版本

```bash
curl -X POST http://localhost:8080/api/v1/repos/repo-001/commits \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"message":"initial commit","files":[{"path":"train.py","action":"added"}]}'
```

### 5. 查看提交历史与差异

```bash
# 提交历史
curl http://localhost:8080/api/v1/repos/repo-001/commits

# 差异对比
curl http://localhost:8080/api/v1/repos/repo-001/commits/abc123/diff
```

### 6. 一键触发实验运行

```bash
curl -X POST http://localhost:8080/api/v1/repos/repo-001/experiment-runs \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "id":"run-001","type":"training","commitHash":"abc123",
    "modelWeight":"s3://models/v1/model.pt",
    "params":{"lr":0.001,"epochs":10},
    "envConfig":{"gpu":"A100","image":"mini-ml-trainer:latest"}
  }'

# 查看运行状态
curl http://localhost:8080/api/v1/repos/repo-001/experiment-runs
```

### 7. AI 辅助编辑

```bash
# 代码补全
curl -X POST http://localhost:8080/api/v1/ai/assist \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"action":"complete","code":"import torch.nn as nn\nclass Model(nn.Module):","language":"python"}'

# 错误修复
curl -X POST http://localhost:8080/api/v1/ai/assist \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"action":"fix","code":"def train(model, lr):","language":"python","context":"TypeError: missing arg"}'

# 功能生成
curl -X POST http://localhost:8080/api/v1/ai/assist \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"action":"generate","prompt":"实现一个简单的 MNIST 分类器","language":"python"}'
```

---

## API 端点一览

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/v1/workspaces` | 创建工作空间 |
| GET | `/api/v1/workspaces` | 工作空间列表 |
| GET | `/api/v1/workspaces/:id` | 工作空间详情 |
| DELETE | `/api/v1/workspaces/:id` | 删除工作空间 |
| POST | `/api/v1/workspaces/:id/repos` | 创建仓库 |
| GET | `/api/v1/workspaces/:id/repos` | 仓库列表 |
| GET | `/api/v1/repos/:id` | 仓库详情 |
| DELETE | `/api/v1/repos/:id` | 删除仓库 |
| PUT | `/api/v1/repos/:id/files/:path` | 保存文件 |
| GET | `/api/v1/repos/:id/files/:path` | 读取文件 |
| GET | `/api/v1/repos/:id/files` | 文件目录树 |
| DELETE | `/api/v1/repos/:id/files/:path` | 删除文件 |
| POST | `/api/v1/repos/:id/commits` | 创建 commit |
| GET | `/api/v1/repos/:id/commits` | commit 历史 |
| GET | `/api/v1/repos/:id/commits/:hash/diff` | commit 差异对比 |
| POST | `/api/v1/repos/:id/experiment-runs` | 一键触发实验运行 |
| GET | `/api/v1/repos/:id/experiment-runs` | 实验运行列表 |
| POST | `/api/v1/ai/assist` | AI 辅助编辑 |

---

## 数据模型

| 表 | 用途 | 关键字段 |
|---|---|---|
| `workspace` | 工作空间 | id, user_id, name, config |
| `repository` | 代码仓库 | id, workspace_id, name, language, config |
| `repo_file` | 文件系统 | repo_id, path, content, is_dir |
| `repo_commit` | 版本控制 | repo_id, hash, parent_hash, message, files_added |
| `experiment_run` | 实验运行 | id, repo_id, type, model_weight, params, env_config, status |

---

## 架构说明

```
POST /api/v1/workspaces          ──> handler.WorkspaceCreateHandler
                                    ──> logic.IDEWorkspaceLogic.Create
                                    ──> store.CreateWorkspace

POST /api/v1/workspaces/:id/repos ──> handler.RepoCreateHandler
                                    ──> logic.IDERepositoryLogic.CreateRepo
                                    ──> store.CreateRepository

PUT  /api/v1/repos/:id/files/:path ──> handler.RepoSaveFileHandler
                                    ──> logic.IDERepositoryLogic.SaveFile
                                    ──> store.SaveRepoFile (ON CONFLICT UPDATE)

POST /api/v1/repos/:id/commits   ──> handler.CommitCreateHandler
                                    ──> logic.IDERepositoryLogic.CreateCommit
                                    ──> store.CreateCommit (sha256 hash + parent chain)

GET  /api/v1/repos/:id/commits/:hash/diff ──> handler.CommitDiffHandler
                                    ──> store.GetCommitDiff

POST /api/v1/repos/:id/experiment-runs ──> handler.ExperimentRunCreateHandler
                                    ──> logic.IDERepositoryLogic.CreateExperimentRun
                                    ──> 异步触发实验 (triggerExperiment)

POST /api/v1/ai/assist           ──> handler.AIAssistHandler
                                    ──> logic.AIAssistLogic.Assist
                                    ──> complete/fix/generate/explain 分发
```

分层遵循项目架构铁律：`handler → logic → store → model`。
