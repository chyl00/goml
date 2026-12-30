package logic

import (
	"fmt"

	"base/internal/config"
)

// 训练类任务共享默认值与校验（训练任务、训练流水线复用，避免两处默认值漂移）。
const (
	defaultTrainingImage      = "mini-ml-trainer:cpu"
	defaultTrainingExperiment = "ml-platform"
	defaultTrainingTimeout    = int32(3600)
	maxTrainingTimeout        = int32(86400)
	defaultTrainingBackoff    = int32(2)
	defaultDatasetBucket      = "datasets"
)

func defaultTrainingImageFor(cfg config.Config, image string) string {
	if image != "" {
		return image
	}
	if cfg.Training.Image != "" {
		return cfg.Training.Image
	}
	return defaultTrainingImage
}

// trainingDatasetBucket 返回数据集对象存储 bucket（配置为空时回退 datasets）。
func trainingDatasetBucket(cfg config.Config) string {
	if cfg.Training.DatasetBucket != "" {
		return cfg.Training.DatasetBucket
	}
	return defaultDatasetBucket
}

func defaultTrainingExperimentName(cfg config.Config, name string) string {
	if name != "" {
		return name
	}
	if cfg.Training.ExperimentName != "" {
		return cfg.Training.ExperimentName
	}
	return defaultTrainingExperiment
}

func resolveTrainingTimeout(cfg config.Config, timeoutSeconds int32) (int32, error) {
	if timeoutSeconds == 0 {
		timeoutSeconds = defaultTrainingTimeout
		if cfg.Training.TimeoutSeconds != 0 {
			timeoutSeconds = cfg.Training.TimeoutSeconds
		}
	}
	if timeoutSeconds < 0 || timeoutSeconds > maxTrainingTimeout {
		return 0, fmt.Errorf("%w: timeoutSeconds must be in [0, 86400]", ErrInvalidArgument)
	}
	return timeoutSeconds, nil
}

func resolveTrainingBackoff(cfg config.Config, backoffLimit int32) int32 {
	if backoffLimit != 0 {
		return backoffLimit
	}
	if cfg.Training.DefaultBackoffLimit != 0 {
		return cfg.Training.DefaultBackoffLimit
	}
	return defaultTrainingBackoff
}
