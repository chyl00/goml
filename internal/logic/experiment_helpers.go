package logic

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/types"
)

var archiveNameSanitizer = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// generateResourceID 生成服务端唯一资源 ID（时间戳毫秒 + 随机十六进制，带业务前缀）。
func generateResourceID(prefix string) string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), hex.EncodeToString(buf))
}

// sanitizePathSegment 清理模型名/版本号用于归档路径：拒绝路径穿越与非法字符。
func sanitizePathSegment(raw string) string {
	s := strings.TrimSpace(raw)
	s = archiveNameSanitizer.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._-")
	if s == "" || s == "." || s == ".." {
		return "unnamed"
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// modelArchiveRootDir 权重统一归档根目录，可通过 MODEL_ARCHIVE_DIR 自定义。
func modelArchiveRootDir() string {
	if dir := strings.TrimSpace(os.Getenv("MODEL_ARCHIVE_DIR")); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "mini-compute-model-archive")
}

// modelWeightRootDir 允许读取的本地权重源根目录，可通过 MODEL_WEIGHT_ROOT 配置；
// 未配置时仅允许读取归档目录，避免把任意文件系统路径当作模型权重读取（P0-04）。
func modelWeightRootDir() string {
	if dir := strings.TrimSpace(os.Getenv("MODEL_WEIGHT_ROOT")); dir != "" {
		return dir
	}
	return modelArchiveRootDir()
}

var allowedWeightExtensions = map[string]bool{
	".pt": true, ".pth": true, ".ckpt": true, ".bin": true, ".safetensors": true,
	".onnx": true, ".h5": true, ".pb": true, ".pkl": true, ".joblib": true,
	".model": true, ".weights": true, ".tflite": true, ".gguf": true,
}

// resolveSafeLocalWeightPath 解析并校验本地权重路径：
//  1. 拒绝空路径、带 NUL 的路径与未授权后缀（避免 /etc/passwd 等任意文件读取）；
//  2. 拒绝符号链接与非普通文件（目录/设备/管道）；
//  3. 解析后必须位于 MODEL_WEIGHT_ROOT 或归档根目录之内，杜绝 .. 与 symlink 逃逸。
func resolveSafeLocalWeightPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || isExternalWeightPath(raw) || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsupported weight path")
	}
	raw = strings.TrimPrefix(raw, "file://")
	if raw == "" {
		return "", fmt.Errorf("empty weight path")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	if !allowedWeightExtensions[strings.ToLower(filepath.Ext(abs))] {
		return "", fmt.Errorf("weight file extension not allowed")
	}
	linfo, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("weight path must not be a symlink")
	}
	if !linfo.Mode().IsRegular() {
		return "", fmt.Errorf("weight path must be a regular file")
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	realInfo, err := os.Stat(realPath)
	if err != nil || !realInfo.Mode().IsRegular() {
		return "", fmt.Errorf("weight path is not a readable regular file")
	}
	for _, root := range []string{modelWeightRootDir(), modelArchiveRootDir()} {
		absRoot, err := filepath.Abs(strings.TrimSpace(root))
		if err != nil || strings.TrimSpace(root) == "" {
			continue
		}
		realRoot := absRoot
		if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
			realRoot = resolved
		}
		rel, err := filepath.Rel(realRoot, realPath)
		if err != nil {
			continue
		}
		if rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return realPath, nil
		}
	}
	return "", fmt.Errorf("weight path outside allowed roots")
}

func copyFileAndHash(src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		return "", 0, err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0640)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), in)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return "", 0, copyErr
	}
	if syncErr != nil {
		_ = os.Remove(dst)
		return "", 0, syncErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return "", 0, closeErr
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// modelArchiveRootAbs 返回归档根目录的绝对路径，用于归档路径边界校验。
func modelArchiveRootAbs() (string, error) {
	return filepath.Abs(strings.TrimSpace(modelArchiveRootDir()))
}

// isInsideModelArchiveRoot 判断路径是否位于归档根目录内（拒绝 .. 与根目录自身）。
func isInsideModelArchiveRoot(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	rootAbs, err := modelArchiveRootAbs()
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(rootAbs, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// sha256File 计算本地文件 SHA-256 与大小（用于校验已归档权重的完整性/不可变性）。
func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// removeArchivedModelWeight 只删除归档根目录内的物理权重文件，拒绝清理外部 s3/http 引用或任意路径。
func removeArchivedModelWeight(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	if !isInsideModelArchiveRoot(path) {
		return fmt.Errorf("weight path outside archive root: %s", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove archived weight: %w", err)
	}
	_ = os.Remove(filepath.Dir(abs))
	return nil
}

// modelArchiveVersionDir 归档版本目录：在清洗后的模型名/版本号后附加模型名+版本哈希后缀，
// 避免非法字符替换/截断导致不同模型或版本清洗后碰撞到同一路径而互相覆盖。
func modelArchiveVersionDir(modelName, version string) string {
	sum := sha256.Sum256([]byte(modelName + "\x00" + version))
	digest := hex.EncodeToString(sum[:6])
	return filepath.Join(modelArchiveRootDir(), sanitizePathSegment(modelName), sanitizePathSegment(version)+"-"+digest)
}

// archiveModelWeight 统一归档模型权重：
//   - 本地存在的文件：复制到归档目录并计算 SHA256/大小，状态 archived；
//   - s3/http/https/minio URI：无法在本地读取，记录为外部引用 external；
//   - 空路径或本地文件不存在：状态 missing（不阻塞版本注册，可通过重新归档刷新）。
//
// 返回归档路径、SHA256、状态、文件大小。
func archiveModelWeight(modelName, version, weightPath string) (archivePath, shaHex, status string, size int64) {
	raw := strings.TrimSpace(weightPath)
	if raw == "" {
		return "", "", "missing", 0
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "s3://") || strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "minio://") {
		return "", "", "external", 0
	}
	absLocal, err := resolveSafeLocalWeightPath(raw)
	if err != nil {
		return "", "", "missing", 0
	}
	dstDir := modelArchiveVersionDir(modelName, version)
	name := filepath.Base(absLocal)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "weight.bin"
	}
	dst := filepath.Join(dstDir, name)
	if err := os.MkdirAll(dstDir, 0750); err != nil {
		return "", "", "missing", 0
	}
	tmpFile, err := os.CreateTemp(dstDir, ".weight-*.tmp")
	if err != nil {
		return "", "", "missing", 0
	}
	tmp := tmpFile.Name()
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmp)
		return "", "", "missing", 0
	}
	sha, n, err := copyFileAndHash(absLocal, tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return "", "", "missing", 0
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", "", "missing", 0
	}
	return dst, sha, "archived", n
}

// jsonToMap 把任意 JSON 值/JSON 字符串转为 map[string]any（非对象返回 nil）。
func jsonToMap(v any) map[string]any {
	if v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(s), &out); err == nil {
			return out
		}
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func isEmptyJSONValue(v any) bool {
	if v == nil {
		return true
	}
	if m := jsonToMap(v); len(m) > 0 {
		return false
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == "" || strings.TrimSpace(s) == "{}"
	}
	// 对象/数组结构（map/slice）若既非空字符串也非空 map，jsonToMap 为空按空值处理。
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

func displayValue(v any, exists bool) string {
	if !exists {
		return "(未设置)"
	}
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%v", v)
}

// computeAblationDiff 自动计算当前版本相对基线的超参数变量差异（字段 -> "旧值 → 新值"）。
// 结果按字段名排序输出，保证同一组输入生成稳定 JSON，方便版本对比与测试。
func computeAblationDiff(base, current any) map[string]any {
	bm := jsonToMap(base)
	cm := jsonToMap(current)
	out := map[string]any{}
	keys := map[string]struct{}{}
	for k := range bm {
		keys[k] = struct{}{}
	}
	for k := range cm {
		keys[k] = struct{}{}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		bv, bok := bm[k]
		cv, cok := cm[k]
		if bok && cok && reflect.DeepEqual(bv, cv) {
			continue
		}
		out[k] = fmt.Sprintf("%s → %s", displayValue(bv, bok), displayValue(cv, cok))
	}
	return out
}

func metricFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n)
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// computeMetricDeltas 计算数值型指标相对基线的增量与变化字段（当前 - 基线）。
func computeMetricDeltas(base, current any) (map[string]float64, []string) {
	bm := jsonToMap(base)
	cm := jsonToMap(current)
	deltas := map[string]float64{}
	changed := []string{}
	for k, cv := range cm {
		cf, ok := metricFloat64(cv)
		if !ok {
			continue
		}
		var bf float64
		if bv, exists := bm[k]; exists {
			if parsed, ok := metricFloat64(bv); ok {
				bf = parsed
			}
		}
		delta := cf - bf
		if math.Abs(delta) > 1e-12 {
			deltas[k] = delta
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return deltas, changed
}

func diffModelVersions(base, current *model.ModelVersion) []types.ModelVersionDiff {
	baseMap := jsonToMap(base.Hyperparams)
	curMap := jsonToMap(current.Hyperparams)
	keys := map[string]struct{}{}
	for k := range baseMap {
		keys[k] = struct{}{}
	}
	for k := range curMap {
		keys[k] = struct{}{}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	out := []types.ModelVersionDiff{}
	for _, field := range sorted {
		bv, bok := baseMap[field]
		cv, cok := curMap[field]
		if bok && cok && reflect.DeepEqual(bv, cv) {
			continue
		}
		out = append(out, types.ModelVersionDiff{
			Field:  field,
			Value1: bv,
			Value2: cv,
			Diff:   fmt.Sprintf("%s → %s", displayValue(bv, bok), displayValue(cv, cok)),
		})
	}
	return out
}
