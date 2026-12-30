package logic

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"gopkg.in/yaml.v2"

	"base/internal/model"
	"base/internal/types"
)

const (
	maxRepoPathLen            = 512
	maxRepoPathSegmentLen     = 128
	maxExperimentCodeBytes    = 256 * 1024
	maxExperimentSnapshotFile = 128 * 1024
	maxDiffCells              = 2_000_000
)

// normalizeRepoPath 校验并规范化仓库内相对路径（禁止穿越、绝对路径、控制字符与 shell 危险字符）。
func normalizeRepoPath(raw string) (string, error) {
	p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if p == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidArgument)
	}
	if strings.HasPrefix(p, "/") || path.IsAbs(p) {
		return "", fmt.Errorf("%w: absolute path is not allowed", ErrInvalidArgument)
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidArgument)
	}
	if len(p) > maxRepoPathLen {
		return "", fmt.Errorf("%w: path exceeds %d bytes", ErrInvalidArgument, maxRepoPathLen)
	}
	if strings.ContainsAny(p, "\x00\r\n\t") {
		return "", fmt.Errorf("%w: path contains control characters", ErrInvalidArgument)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" {
			return "", fmt.Errorf("%w: path contains empty segment", ErrInvalidArgument)
		}
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: path traversal is not allowed", ErrInvalidArgument)
		}
		if len(seg) > maxRepoPathSegmentLen {
			return "", fmt.Errorf("%w: path segment exceeds %d bytes", ErrInvalidArgument, maxRepoPathSegmentLen)
		}
		for _, r := range seg {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-@+", r) {
				continue
			}
			return "", fmt.Errorf("%w: path contains unsupported character %q", ErrInvalidArgument, r)
		}
	}
	return p, nil
}

// mergeRepoSnapshot 从文件列表构建提交快照（path -> content，忽略目录）。
func mergeRepoSnapshot(files []*model.RepoFile) map[string]string {
	snapshot := make(map[string]string, len(files))
	for _, f := range files {
		if f == nil || f.IsDir {
			continue
		}
		snapshot[f.Path] = f.Content
	}
	return snapshot
}

// splitFileLines 拆分文本行（兼容 CRLF，忽略末尾换行产生的空行）。
func splitFileLines(content string) []string {
	if content == "" {
		return nil
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffFileLines 基于 LCS 生成逐行差异（大文件退化为整文件替换，控制内存与耗时）。
func diffFileLines(oldContent, newContent string) ([]types.DiffLine, int, int) {
	oldLines := splitFileLines(oldContent)
	newLines := splitFileLines(newContent)
	out := make([]types.DiffLine, 0, len(oldLines)+len(newLines))
	n, m := len(oldLines), len(newLines)
	// 直接相等快速路径
	if oldContent == newContent {
		for i, line := range oldLines {
			out = append(out, types.DiffLine{Type: "equal", OldLine: i + 1, NewLine: i + 1, Content: line})
		}
		return out, 0, 0
	}
	cells := int64(n+1) * int64(m+1)
	if cells > maxDiffCells {
		for i, line := range oldLines {
			out = append(out, types.DiffLine{Type: "del", OldLine: i + 1, Content: line})
		}
		for j, line := range newLines {
			out = append(out, types.DiffLine{Type: "add", NewLine: j + 1, Content: line})
		}
		return out, m, n
	}
	width := m + 1
	dp := make([]int32, int(cells))
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i*width+j] = dp[(i+1)*width+j+1] + 1
			} else if dp[(i+1)*width+j] >= dp[i*width+j+1] {
				dp[i*width+j] = dp[(i+1)*width+j]
			} else {
				dp[i*width+j] = dp[i*width+j+1]
			}
		}
	}
	additions, deletions := 0, 0
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			out = append(out, types.DiffLine{Type: "equal", OldLine: i + 1, NewLine: j + 1, Content: oldLines[i]})
			i++
			j++
		case dp[(i+1)*width+j] >= dp[i*width+j+1]:
			out = append(out, types.DiffLine{Type: "del", OldLine: i + 1, Content: oldLines[i]})
			deletions++
			i++
		default:
			out = append(out, types.DiffLine{Type: "add", NewLine: j + 1, Content: newLines[j]})
			additions++
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, types.DiffLine{Type: "del", OldLine: i + 1, Content: oldLines[i]})
		deletions++
	}
	for ; j < m; j++ {
		out = append(out, types.DiffLine{Type: "add", NewLine: j + 1, Content: newLines[j]})
		additions++
	}
	return out, additions, deletions
}

// buildFileDiff 构造单文件内容级 diff。
func buildFileDiff(filePath, action, oldContent, newContent string) types.DiffFile {
	lines, additions, deletions := diffFileLines(oldContent, newContent)
	return types.DiffFile{
		Path:       filePath,
		Action:     action,
		OldContent: oldContent,
		NewContent: newContent,
		OldLine:    len(splitFileLines(oldContent)),
		NewLine:    len(splitFileLines(newContent)),
		Additions:  additions,
		Deletions:  deletions,
		Lines:      lines,
	}
}

// collectChangedPaths 合并 commit 声明文件与快照实际差异路径，确保历史 commit 也能展示真实 diff。
func collectChangedPaths(declared []map[string]any, oldSnap, newSnap map[string]string) []string {
	actions := make(map[string]string, len(declared))
	order := make([]string, 0, len(declared))
	for _, f := range declared {
		p, _ := f["path"].(string)
		a, _ := f["action"].(string)
		if p == "" {
			continue
		}
		if _, ok := actions[p]; !ok {
			order = append(order, p)
		}
		actions[p] = a
	}
	// 补上快照中真实变化但未声明的路径
	seen := make(map[string]struct{}, len(actions))
	for p := range actions {
		seen[p] = struct{}{}
	}
	extra := make([]string, 0)
	for p, newContent := range newSnap {
		oldContent, ok := oldSnap[p]
		if ok && oldContent == newContent {
			continue
		}
		if _, exists := seen[p]; !exists {
			extra = append(extra, p)
		}
	}
	for p := range oldSnap {
		if _, ok := newSnap[p]; ok {
			continue
		}
		if _, exists := seen[p]; !exists {
			extra = append(extra, p)
		}
	}
	sort.Strings(extra)
	order = append(order, extra...)
	sort.Strings(order)
	return order
}

func actionForSnapshotPath(p string, oldSnap, newSnap map[string]string, declaredAction string) string {
	_, oldOK := oldSnap[p]
	_, newOK := newSnap[p]
	switch {
	case !oldOK && newOK:
		return "added"
	case oldOK && !newOK:
		return "deleted"
	case oldOK && newOK:
		if declaredAction == "modified" || declaredAction == "added" || oldSnap[p] != newSnap[p] {
			return "modified"
		}
		return declaredAction
	}
	return declaredAction
}

func asStringMap(v any) map[string]any {
	if v == nil {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func asIntValue(v any, def int) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return def
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func isValidEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter && r != '_' {
			return false
		}
		if !isLetter && !isDigit && r != '_' {
			return false
		}
	}
	return true
}

// reservedExperimentEnvKeys 平台保留环境变量，禁止用户在仓库配置或运行配置中覆盖。
var reservedExperimentEnvKeys = map[string]struct{}{
	"PATH": {}, "HOME": {}, "SHELL": {}, "USER": {}, "PWD": {}, "OLDPWD": {},
	"LD_PRELOAD": {}, "LD_LIBRARY_PATH": {}, "DYLD_INSERT_LIBRARIES": {}, "DYLD_LIBRARY_PATH": {},
	"MODEL_WEIGHT": {}, "IDE_RUN_ID": {}, "IDE_REPO_ID": {},
}

func isReservedExperimentEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if _, ok := reservedExperimentEnvKeys[upper]; ok {
		return true
	}
	return strings.HasPrefix(upper, "IDE_")
}

// normalizeExperimentEnv 校验并归一化仓库/运行环境变量映射。
func normalizeExperimentEnv(raw any) (map[string]string, error) {
	out := map[string]string{}
	if raw == nil {
		return out, nil
	}
	m := asStringMap(raw)
	for k, v := range m {
		if !isValidEnvKey(k) {
			return nil, fmt.Errorf("%w: invalid env key %q", ErrInvalidArgument, k)
		}
		if isReservedExperimentEnvKey(k) {
			return nil, fmt.Errorf("%w: reserved env key %q cannot be overridden", ErrInvalidArgument, k)
		}
		switch v.(type) {
		case map[string]any, []any:
			return nil, fmt.Errorf("%w: env key %q value must be scalar", ErrInvalidArgument, k)
		}
		out[k] = fmt.Sprint(v)
	}
	return out, nil
}

func isSensitiveEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	for _, token := range []string{"TOKEN", "SECRET", "PASSWORD", "PASSWD", "API_KEY", "APIKEY", "ACCESS_KEY", "PRIVATE_KEY", "CREDENTIAL"} {
		if strings.Contains(upper, token) {
			return true
		}
	}
	return false
}

// redactExperimentRunEnv 在运行详情返回前对敏感环境变量值脱敏（不修改存储内容）。
func redactExperimentRunEnv(er *model.ExperimentRun) {
	if er == nil || er.EnvConfig == nil {
		return
	}
	envCfg := asStringMap(er.EnvConfig)
	envMap := asStringMap(envCfg["env"])
	changed := false
	for k := range envMap {
		if isSensitiveEnvKey(k) {
			envMap[k] = "******"
			changed = true
		}
	}
	if changed {
		envCfg["env"] = envMap
		er.EnvConfig = envCfg
	}
}

// configMap 兼容仓库配置以 JSON 对象或 JSON 字符串形态存储。
func configMap(v any) map[string]any {
	if raw, ok := v.(string); ok {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return map[string]any{}
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(trimmed), &out); err == nil && out != nil {
			return out
		}
		return map[string]any{}
	}
	return asStringMap(v)
}

// repoDependencies 读取仓库 config.dependencies / config.packages，统一为去重后的依赖行。
func repoDependencies(cfg map[string]any) []string {
	raw := cfg["dependencies"]
	if raw == nil {
		raw = cfg["packages"]
	}
	out := make([]string, 0)
	seen := map[string]struct{}{}
	add := func(s string) {
		for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if _, ok := seen[line]; ok {
				continue
			}
			seen[line] = struct{}{}
			out = append(out, line)
		}
	}
	switch list := raw.(type) {
	case []string:
		for _, item := range list {
			add(item)
		}
	case []any:
		for _, item := range list {
			if sum, ok := item.(string); ok {
				add(sum)
			}
		}
	case string:
		for _, item := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' }) {
			add(item)
		}
	}
	return out
}

func pythonLikeLanguage(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "", "python", "py":
		return true
	default:
		return false
	}
}

// preparePythonRequirements 决定实验运行时安装的依赖文件：
//   - 仅仓库快照有 requirements.txt：直接安装 requirements.txt；
//   - 仅 config.dependencies 有值：生成 .ide-requirements.txt；
//   - 两者都有：合并去重生成 .ide-requirements.txt。
func preparePythonRequirements(repoCfg map[string]any, snapshot map[string]string, language string) (path, content string, generated bool, err error) {
	deps := repoDependencies(repoCfg)
	reqSnap, hasSnapshotReq := snapshot["requirements.txt"]
	if len(deps) == 0 && !hasSnapshotReq {
		return "", "", false, nil
	}
	if !pythonLikeLanguage(language) && len(deps) == 0 {
		return "", "", false, nil
	}
	if hasSnapshotReq && len(deps) == 0 {
		return "requirements.txt", "", false, nil
	}
	lines := make([]string, 0, len(deps)+8)
	seen := map[string]struct{}{}
	addLine := func(line string) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		lines = append(lines, trimmed)
	}
	if hasSnapshotReq {
		for _, line := range strings.Split(strings.ReplaceAll(reqSnap, "\r\n", "\n"), "\n") {
			addLine(line)
		}
	}
	for _, dep := range deps {
		addLine(dep)
	}
	if len(lines) == 0 {
		return "", "", false, nil
	}
	return ".ide-requirements.txt", strings.Join(lines, "\n") + "\n", true, nil
}

// experimentJobID 由实验运行 ID 派生稳定的训练任务 ID（满足 K8s 名称 <=63 字符约束）。
func experimentJobID(runID string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(runID) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "run"
	}
	id := "ide-" + slug
	if len(id) <= 63 {
		return id
	}
	sum := sha256.Sum256([]byte(runID))
	return "ide-" + hex.EncodeToString(sum[:])[:20]
}

// chooseExperimentEntry 按仓库语言与运行类型选择默认入口文件。
func chooseExperimentEntry(snapshot map[string]string, language, runType string) (string, string) {
	candidates := []string{"train.py", "main.py", "run.py", "app.py"}
	if runType == "inference" {
		candidates = []string{"infer.py", "predict.py", "train.py", "main.py", "app.py"}
	}
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang == "" {
		lang = "python"
	}
	switch lang {
	case "python", "py":
		for _, c := range candidates {
			if _, ok := snapshot[c]; ok {
				return "python", c
			}
		}
	case "javascript", "js", "typescript", "ts":
		for _, c := range []string{"index.js", "main.js", "train.js", "infer.js", "index.ts", "main.ts"} {
			if _, ok := snapshot[c]; ok {
				return "node", c
			}
		}
	case "shell", "bash", "sh":
		for _, c := range []string{"run.sh", "train.sh", "main.sh"} {
			if _, ok := snapshot[c]; ok {
				return "bash", c
			}
		}
	case "go":
		if _, ok := snapshot["main.go"]; ok {
			return "go", "run ."
		}
	}
	return "", ""
}

type experimentLaunch struct {
	Req            *types.SubmitTrainingReq
	DisplayCommand string
	Entrypoint     string
	CodeFiles      int
	CodeBytes      int
}

// buildExperimentLaunch 把仓库代码快照 + 运行参数 + 环境配置组装为真实 TrainingJob 提交请求。
// 代码会以 base64 内联注入容器启动脚本（在 /workspace 中还原），无需额外依赖即可执行仓库代码。
func buildExperimentLaunch(er *model.ExperimentRun, repo *model.Repository, snapshot map[string]string, author string) (*experimentLaunch, error) {
	params := asStringMap(er.Params)
	envCfg := asStringMap(er.EnvConfig)

	image, _ := envCfg["image"].(string)
	workers := asIntValue(envCfg["workers"], 1)
	if workers < 1 || workers > 100 {
		return nil, fmt.Errorf("%w: workers must be in [1, 100]", ErrInvalidArgument)
	}
	gpuPerWorker := asIntValue(envCfg["gpuPerWorker"], 0)
	if gpuPerWorker < 0 {
		return nil, fmt.Errorf("%w: gpuPerWorker must be >= 0", ErrInvalidArgument)
	}
	timeoutSeconds := asIntValue(envCfg["timeoutSeconds"], 0)
	if timeoutSeconds < 0 || timeoutSeconds > 86400 {
		return nil, fmt.Errorf("%w: timeoutSeconds must be in [0, 86400]", ErrInvalidArgument)
	}
	experimentName, _ := envCfg["experimentName"].(string)
	if experimentName == "" {
		experimentName = "ide-" + repo.Name
	}
	modelName, _ := envCfg["modelName"].(string)

	// 解析自定义启动命令：支持字符串（shell）或字符串数组
	rawCommand := params["command"]
	var rawShell string
	var argv []string
	switch c := rawCommand.(type) {
	case string:
		rawShell = strings.TrimSpace(c)
	case []string:
		argv = append(argv, c...)
	case []any:
		for _, item := range c {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				argv = append(argv, strings.TrimSpace(s))
			}
		}
	}
	entrypoint := ""
	if rawShell == "" && len(argv) == 0 {
		interp, entry := chooseExperimentEntry(snapshot, repo.Language, er.Type)
		if interpreterNeeded(interp) {
			entrypoint = entry
			if interp == "go" {
				argv = []string{"go", "run", "."}
			} else {
				argv = []string{interp, entry}
			}
		}
	}
	display := rawShell
	if display == "" && len(argv) > 0 {
		quoted := make([]string, 0, len(argv))
		for _, a := range argv {
			quoted = append(quoted, shellQuote(a))
		}
		display = strings.Join(quoted, " ")
	}
	if display == "" {
		return nil, fmt.Errorf("%w: cannot determine entrypoint; set params.command or add train.py/main.py", ErrInvalidArgument)
	}

	// 还原仓库代码到 /workspace
	var script strings.Builder
	script.WriteString("set -e\nmkdir -p /workspace && cd /workspace\n")
	paths := make([]string, 0, len(snapshot))
	for p := range snapshot {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	totalBytes := 0
	for _, p := range paths {
		clean, err := normalizeRepoPath(p)
		if err != nil {
			return nil, fmt.Errorf("invalid snapshot path %q: %w", p, err)
		}
		content := snapshot[p]
		if len(content) > maxExperimentSnapshotFile {
			return nil, fmt.Errorf("%w: file %s exceeds %d bytes for experiment execution", ErrInvalidArgument, clean, maxExperimentSnapshotFile)
		}
		totalBytes += len(content)
		if totalBytes > maxExperimentCodeBytes {
			return nil, fmt.Errorf("%w: repo code exceeds %d bytes for experiment execution", ErrInvalidArgument, maxExperimentCodeBytes)
		}
		if dir := path.Dir(clean); dir != "." && dir != "" {
			script.WriteString("mkdir -p " + shellQuote(dir) + "\n")
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(content))
		script.WriteString("printf '%s' " + shellQuote(encoded) + " | base64 -d > " + shellQuote(clean) + "\n")
	}

	// 依赖安装：仓库 config.dependencies 与仓库 requirements.txt 统一接入执行链路
	repoCfg := configMap(repo.Config)
	reqPath, reqContent, reqGenerated, err := preparePythonRequirements(repoCfg, snapshot, repo.Language)
	if err != nil {
		return nil, err
	}
	if reqGenerated && reqContent != "" {
		encoded := base64.StdEncoding.EncodeToString([]byte(reqContent))
		script.WriteString("printf '%s' " + shellQuote(encoded) + " | base64 -d > " + shellQuote(reqPath) + "\n")
	}
	if reqPath != "" {
		script.WriteString("echo " + shellQuote("[platform] installing Python dependencies: "+reqPath) + "\n")
		script.WriteString("if command -v pip >/dev/null 2>&1; then\n")
		script.WriteString("  pip install --no-cache-dir -r " + shellQuote(reqPath) + " || { echo " + shellQuote("[platform] Python dependency installation failed: "+reqPath) + " >&2; exit 1; }\n")
		script.WriteString("elif command -v python3 >/dev/null 2>&1; then\n")
		script.WriteString("  python3 -m pip install --no-cache-dir -r " + shellQuote(reqPath) + " || { echo " + shellQuote("[platform] Python dependency installation failed: "+reqPath) + " >&2; exit 1; }\n")
		script.WriteString("elif command -v python >/dev/null 2>&1; then\n")
		script.WriteString("  python -m pip install --no-cache-dir -r " + shellQuote(reqPath) + " || { echo " + shellQuote("[platform] Python dependency installation failed: "+reqPath) + " >&2; exit 1; }\n")
		script.WriteString("else\n")
		script.WriteString("  echo " + shellQuote("[platform] pip not found; cannot install Python dependencies: "+reqPath) + " >&2; exit 1\n")
		script.WriteString("fi\n")
	}

	// 注入环境变量：仓库 config.env 为基础，运行弹窗 env 覆盖；平台保留变量最后注入。
	repoEnv, err := normalizeExperimentEnv(repoCfg["env"])
	if err != nil {
		return nil, err
	}
	runEnv, err := normalizeExperimentEnv(envCfg["env"])
	if err != nil {
		return nil, err
	}
	mergedEnv := make(map[string]string, len(repoEnv)+len(runEnv))
	for k, v := range repoEnv {
		mergedEnv[k] = v
	}
	for k, v := range runEnv {
		mergedEnv[k] = v
	}
	envKeys := make([]string, 0, len(mergedEnv))
	for k := range mergedEnv {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		script.WriteString("export " + k + "=" + shellQuote(mergedEnv[k]) + "\n")
	}
	if er.ModelWeight != "" {
		script.WriteString("export MODEL_WEIGHT=" + shellQuote(er.ModelWeight) + "\n")
	}
	script.WriteString("export IDE_RUN_ID=" + shellQuote(er.ID) + "\n")
	script.WriteString("export IDE_REPO_ID=" + shellQuote(er.RepoID) + "\n")
	if rawShell != "" {
		script.WriteString(rawShell + "\n")
	} else {
		quoted := make([]string, 0, len(argv))
		for _, a := range argv {
			quoted = append(quoted, shellQuote(a))
		}
		script.WriteString(strings.Join(quoted, " ") + "\n")
	}

	// 运行参数转为训练 YAML 配置（保留 lr/epochs/batch_size 等超参，command 不作为超参）
	cfgMap := map[string]any{}
	for k, v := range params {
		if k == "command" || k == "name" {
			continue
		}
		cfgMap[k] = v
	}
	configYAML := ""
	if len(cfgMap) > 0 {
		raw, err := yaml.Marshal(cfgMap)
		if err != nil {
			return nil, fmt.Errorf("%w: encode params config: %v", ErrInvalidArgument, err)
		}
		configYAML = string(raw)
	}

	resources := map[string]string{}
	if rawRes, ok := envCfg["resources"].(map[string]any); ok {
		for k, v := range rawRes {
			resources[k] = fmt.Sprint(v)
		}
	}

	jobID := experimentJobID(er.ID)
	name := strings.TrimSpace(fmt.Sprint(params["name"]))
	if name == "" || name == "<nil>" {
		name = fmt.Sprintf("%s (%s)", repo.Name, er.Type)
	}
	req := &types.SubmitTrainingReq{
		ID:             jobID,
		Name:           name,
		Image:          image,
		Command:        []string{"sh", "-c", script.String()},
		Config:         configYAML,
		Workers:        workers,
		GPUPerWorker:   gpuPerWorker,
		Resources:      resources,
		TimeoutSeconds: int32(timeoutSeconds),
		ExperimentName: experimentName,
		ModelName:      modelName,
		Submitter:      author,
	}
	// 仓库 config.yaml 中的 dataset_id/dataset_version 同样走平台数据集解析与容器环境变量注入。
	if v, ok := params["dataset_id"]; ok {
		req.DatasetID = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := params["dataset_version"]; ok {
		req.DatasetVersion = strings.TrimSpace(fmt.Sprint(v))
	}
	if v, ok := envCfg["spot"].(bool); ok {
		req.Spot = v
	}
	if v, ok := envCfg["resume"].(bool); ok {
		req.Resume = v
	}
	if v, ok := envCfg["checkpointS3Uri"].(string); ok {
		req.CheckpointS3URI = v
	}
	return &experimentLaunch{
		Req:            req,
		DisplayCommand: display,
		Entrypoint:     entrypoint,
		CodeFiles:      len(paths),
		CodeBytes:      totalBytes,
	}, nil
}

func interpreterNeeded(interp string) bool { return interp != "" }

// mapTrainingPhaseToRunStatus 将训练任务阶段映射为实验运行状态。
func mapTrainingPhaseToRunStatus(phase string) string {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case "running":
		return "running"
	case "succeeded", "completed":
		return "completed"
	case "cancelled", "canceled":
		return "cancelled"
	case "failed", "timedout", "timed_out":
		return "failed"
	default:
		return "pending"
	}
}

// sanitizeExperimentID 校验运行 ID 使其可安全用于数据库与训练任务关联。
func sanitizeExperimentID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	if len(id) > 128 {
		return "", fmt.Errorf("%w: id exceeds 128 bytes", ErrInvalidArgument)
	}
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_.@", r) {
			continue
		}
		return "", fmt.Errorf("%w: id contains unsupported character %q", ErrInvalidArgument, r)
	}
	return id, nil
}
