package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"base/internal/model"
	"base/internal/ports"
	"base/internal/svc"
	"base/internal/types"
)

// FormOptionsLogic 汇总前端表单/筛选器可选值：
//   - 枚举、镜像默认值直接取自后端校验常量与配置，避免前端硬编码漂移；
//   - 动态候选仅从当前用户可见资源汇总（沿用列表接口的归属/项目授权口径），不越权泄露。
type FormOptionsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewFormOptionsLogic 构造 FormOptionsLogic。
func NewFormOptionsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FormOptionsLogic {
	return &FormOptionsLogic{ctx: ctx, svcCtx: svcCtx}
}

const formOptionsScanLimit = 1000
const formOptionsPageSize = 200

// Get 返回全局表单选项。
func (l *FormOptionsLogic) Get() (*types.FormOptionsResp, error) {
	resp := &types.FormOptionsResp{
		FinetuneTypes:         []string{"full", "sft", "lora", "qlora", "rlhf"},
		APIKeyScopes:          ports.DefaultScopes(),
		ExportTypes:           []string{"model_version", "experiment_data", "batch"},
		ExportFormats:         []string{"zip", "tar", "tar.gz"},
		DefaultTrainingImage:  defaultTrainingImageFor(l.svcCtx.Config, ""),
		DefaultInferenceImage: "vllm/vllm-openai:latest",
	}

	trainingImages := newStringSet()
	inferenceImages := newStringSet()
	taskImages := newStringSet()
	experimentNames := newStringSet()
	trainingJobIDs := newStringSet()
	modelNames := newStringSet()
	ablationGroups := newStringSet()
	experimentBatches := newStringSet()
	experimenters := newStringSet()
	metricNames := newStringSet()
	hyperparameterNames := newStringSet()
	dataVersions := newStringSet()
	sourceDatasets := newStringSet()
	sourceDatasetVersions := newStringSet()
	codeVersions := newStringSet()
	submitters := newStringSet()
	concurrencyGroups := newStringSet()

	addValue := func(set *stringSet, v string) {
		if s := strings.TrimSpace(v); s != "" {
			set.add(s)
		}
	}

	trainingImages.add(resp.DefaultTrainingImage)
	inferenceImages.add(resp.DefaultInferenceImage)

	// 可见模型版本：聚合筛选维度与指标/超参字段名。
	subject, scoped, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	accessSubject := ""
	if scoped {
		accessSubject = subject
	}
	for offset := 0; offset < formOptionsScanLimit; offset += formOptionsPageSize {
		items, err := l.svcCtx.Store.ListModelVersionsFiltered(l.ctx, model.ModelVersionFilter{
			AccessSubject: accessSubject,
			Limit:         formOptionsPageSize,
			Offset:        offset,
		})
		if err != nil {
			return nil, err
		}
		for _, mv := range items {
			addValue(modelNames, mv.ModelName)
			addValue(ablationGroups, mv.AblationGroup)
			addValue(experimentBatches, mv.ExperimentBatch)
			addValue(experimenters, mv.Experimenter)
			addValue(trainingJobIDs, mv.TrainingJobID)
			collectJSONKeys(mv.Metrics, metricNames)
			collectJSONKeys(mv.Hyperparams, hyperparameterNames)
		}
		if len(items) < formOptionsPageSize {
			break
		}
	}

	// 可见实验数据：聚合数据版本/来源数据集/代码版本与指标/超参字段名。
	for offset := 0; offset < formOptionsScanLimit; offset += formOptionsPageSize {
		items, err := l.svcCtx.Store.ListExperimentDataFiltered(l.ctx, model.ExperimentDataFilter{
			AccessSubject: accessSubject,
			Limit:         formOptionsPageSize,
			Offset:        offset,
		})
		if err != nil {
			return nil, err
		}
		for _, ed := range items {
			addValue(dataVersions, ed.DataVersion)
			addValue(sourceDatasets, ed.SourceDataset)
			addValue(sourceDatasetVersions, ed.SourceDatasetVersion)
			addValue(experimentBatches, ed.ExperimentBatch)
			addValue(experimenters, ed.Experimenter)
			addValue(trainingJobIDs, ed.TrainingJobID)
			addValue(codeVersions, ed.CodeVersion)
			collectJSONKeys(ed.Metrics, metricNames)
			collectJSONKeys(ed.Hyperparams, hyperparameterNames)
		}
		if len(items) < formOptionsPageSize {
			break
		}
	}

	// 可见训练任务：聚合镜像、实验名与任务 ID。
	for offset := 0; offset < formOptionsScanLimit; offset += formOptionsPageSize {
		items, err := l.svcCtx.Store.ListTrainingJobs(l.ctx, "", formOptionsPageSize, offset)
		if err != nil {
			return nil, err
		}
		for _, tj := range items {
			if !actorCanAccessOwner(l.ctx, tj.Submitter) {
				continue
			}
			addValue(trainingImages, tj.Image)
			addValue(experimentNames, tj.ExperimentName)
			addValue(trainingJobIDs, tj.ID)
			addValue(submitters, tj.Submitter)
		}
		if len(items) < formOptionsPageSize {
			break
		}
	}

	// 可见推理服务：聚合推理镜像。
	for offset := 0; offset < formOptionsScanLimit; offset += formOptionsPageSize {
		items, err := l.svcCtx.Store.ListInferenceServices(l.ctx, "", formOptionsPageSize, offset)
		if err != nil {
			return nil, err
		}
		for _, svc := range items {
			if !actorCanAccessOwner(l.ctx, svc.Submitter) {
				continue
			}
			addValue(inferenceImages, svc.Image)
			addValue(submitters, svc.Submitter)
		}
		if len(items) < formOptionsPageSize {
			break
		}
	}

	// 可见任务：聚合镜像/提交人/并发分组。
	for offset := 0; offset < formOptionsScanLimit; offset += formOptionsPageSize {
		items, err := l.svcCtx.Store.List(l.ctx, "", formOptionsPageSize, offset)
		if err != nil {
			return nil, err
		}
		for _, task := range items {
			if !actorCanAccessOwner(l.ctx, task.Submitter) {
				continue
			}
			addValue(taskImages, task.Image)
			addValue(submitters, task.Submitter)
			addValue(concurrencyGroups, task.ConcurrencyGroup)
		}
		if len(items) < formOptionsPageSize {
			break
		}
	}

	resp.TrainingImages = sortedValues(trainingImages)
	resp.InferenceImages = sortedValues(inferenceImages)
	resp.TaskImages = sortedValues(taskImages)
	resp.ExperimentNames = sortedValues(experimentNames)
	resp.TrainingJobIDs = sortedValues(trainingJobIDs)
	resp.ModelNames = sortedValues(modelNames)
	resp.AblationGroups = sortedValues(ablationGroups)
	resp.ExperimentBatches = sortedValues(experimentBatches)
	resp.Experimenters = sortedValues(experimenters)
	resp.MetricNames = sortedValues(metricNames)
	resp.HyperparameterNames = sortedValues(hyperparameterNames)
	resp.DataVersions = sortedValues(dataVersions)
	resp.SourceDatasets = sortedValues(sourceDatasets)
	resp.SourceDatasetVersions = sortedValues(sourceDatasetVersions)
	resp.CodeVersions = sortedValues(codeVersions)
	resp.Submitters = sortedValues(submitters)
	resp.ConcurrencyGroups = sortedValues(concurrencyGroups)
	return resp, nil
}

type stringSet map[string]struct{}

func newStringSet() *stringSet {
	return &stringSet{}
}

func (s *stringSet) add(v string) {
	(*s)[v] = struct{}{}
}

func sortedValues(s *stringSet) []string {
	out := make([]string, 0, len(*s))
	for v := range *s {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// collectJSONKeys 从 JSON 对象（map 或原始 JSON 字符串/字节）提取字段名，忽略非对象。
func collectJSONKeys(v any, set *stringSet) {
	if v == nil {
		return
	}
	var m map[string]any
	switch raw := v.(type) {
	case map[string]any:
		m = raw
	case string:
		if !strings.HasPrefix(strings.TrimSpace(raw), "{") || json.Unmarshal([]byte(raw), &m) != nil {
			return
		}
	case []byte:
		if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
			return
		}
	default:
		b, err := json.Marshal(raw)
		if err != nil || json.Unmarshal(b, &m) != nil {
			return
		}
	}
	for k := range m {
		if key := strings.TrimSpace(k); key != "" {
			set.add(key)
		}
	}
}
