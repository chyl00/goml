# 项目协作规则

## 自动提交、推送与 CI 部署

- 每次完成代码修改并通过必要验证后，**自动执行** `git add`、`git commit`、`git push origin main`，无需逐次向用户确认。
- 推送后必须检查 GitHub Actions CI/CD（backend-lint、frontend-lint、backend-test、docker-build、deploy）是否触发并全部通过；若失败，先定位修复并重新提交推送，直到链路通过。
- CI 部署后核验 60 服务器容器已更新、健康检查通过（`http://100.74.90.37:8088/healthz`、`/readyz`），并向用户汇报访问入口与验证结果。
- 不打印密码、Token、密钥等敏感信息；不改动既有红线文件与权重。