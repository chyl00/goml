package worker

import (
	"context"
	"log"
	"strconv"
	"time"

	"base/internal/config"
	"base/internal/k8s"
	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/queue"
	"base/internal/store"
	"fmt"

	"base/internal/util"
)

// trainingNamespace 训练 CRD 目标命名空间：training.namespace 优先，空则复用 k8s.namespace
func trainingNamespace(cfg *config.Config) string {
	if cfg.Training.Namespace != "" {
		return cfg.Training.Namespace
	}
	if cfg.K8s.Namespace != "" {
		return cfg.K8s.Namespace
	}
	return "default"
}

// trainingPodEnv 构造注入训练 Pod 的平台环境变量（MLflow / MinIO / 续训 / 模型注册 / SageMaker / Vertex AI 兼容）。
// 路径全部来自 config（Viper YAML + env 覆盖），禁止在业务代码中硬编码绝对路径或凭证默认值。
func trainingPodEnv(cfg *config.Config, t *model.TrainingJob) map[string]string {
	env := map[string]string{
		"MLFLOW_TRACKING_URI":    cfg.MLflow.PodTrackingURI,
		"MLFLOW_EXPERIMENT_NAME": t.ExperimentName,
		"MLFLOW_EXPERIMENT_ID":   t.MLflowExperimentID,
		"MLFLOW_RUN_ID":          t.MLflowRunID,
		"MINIO_ENDPOINT":         cfg.Minio.PodEndpoint,
		"MINIO_ACCESS_KEY":       cfg.Minio.AccessKey,
		"MINIO_SECRET_KEY":       cfg.Minio.SecretKey,
		"RESUME":                 strconv.FormatBool(t.Resume),
		"CHECKPOINT_S3_URI":      t.CheckpointS3URI,
		"CHECKPOINT_INTERVAL":    strconv.Itoa(cfg.Training.CheckpointInterval),
		"SPOT":                   strconv.FormatBool(t.Spot),
		"MODEL_NAME":             t.ModelName,
		"REGISTER_MODEL":         strconv.FormatBool(t.ModelName != ""),
		"MODEL_BUCKET":           cfg.Training.ModelBucket,
		// SageMaker 规范环境变量
		"SM_MODEL_DIR":          cfg.Training.ModelDir,
		"SM_CHANNEL_TRAIN":      cfg.Training.DatasetDir,
		"SM_CHANNEL_VALIDATION": cfg.Training.ValidationDir,
		"SM_OUTPUT_DATA_DIR":    cfg.Training.OutputDir,
		"SM_HYPERPARAMETERS":    k8s.TrainingHyperparametersPath,
		// Vertex AI 规范环境变量（与 SageMaker 路径同源；AIP_STORAGE_URI 可选）
		"AIP_MODEL_DIR":          cfg.Training.ModelDir,
		"AIP_DATASET_TRAIN":      cfg.Training.DatasetDir,
		"AIP_DATASET_VALIDATION": cfg.Training.ValidationDir,
		"AIP_CHECKPOINT_DIR":     cfg.Training.CheckpointDir,
		"AIP_OUTPUT_DIR":         cfg.Training.OutputDir,
	}
	if cfg.Training.StorageURI != "" {
		env["AIP_STORAGE_URI"] = cfg.Training.StorageURI
	}
	// P0-1：平台已解析的数据集版本快照注入容器，训练脚本/自定义代码直接读取对象路径，无需手填 bucket/key。
	if t.DatasetID != "" && t.DatasetObjectKey != "" {
		bucket := t.DatasetBucket
		if bucket == "" {
			bucket = cfg.Training.DatasetBucket
		}
		if bucket == "" {
			bucket = "datasets"
		}
		env["DATASET_ID"] = t.DatasetID
		env["DATASET_VERSION"] = t.DatasetVersion
		env["DATASET_BUCKET"] = bucket
		env["DATASET_KEY"] = t.DatasetObjectKey
		env["DATASET_SHA256"] = t.DatasetSHA256
		env["DATASET_S3_URI"] = "s3://" + bucket + "/" + t.DatasetObjectKey
	}
	return env
}

// runTrainingDispatchLoop 扫描 Pending 训练任务 → 下发 TrainingJob CRD（2s 轮询）
func runTrainingDispatchLoop(ctx context.Context, st store.Store, kc *k8s.Client, cfg *config.Config, namespace string) {
	log.Println("training dispatch loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("training dispatch loop stopped")
			return
		case <-ticker.C:
			jobs, err := st.ListPendingTrainingJobs(ctx, 20)
			if err != nil {
				log.Printf("training dispatch: list pending: %v", err)
				continue
			}
			for _, t := range jobs {
				// P1-07：拉取后到提交前可能已被取消/下发，提交 CRD 前再次校验，避免产生孤儿 CRD
				fresh, err := st.GetTrainingJob(ctx, t.ID)
				if err != nil {
					log.Printf("training dispatch %s: recheck: %v", t.ID, err)
					continue
				}
				if fresh.CancelRequested || fresh.Phase != model.PhasePending || fresh.JobName != "" {
					continue
				}
				spec := &k8s.TrainingJobSpec{
					Image:              t.Image,
					Command:            t.Command,
					Config:             t.Config,
					Workers:            t.Workers,
					GPUPerWorker:       t.GPUPerWorker,
					Resources:          t.Resources,
					TimeoutSeconds:     t.TimeoutSeconds,
					BackoffLimit:       t.BackoffLimit,
					Resume:             t.Resume,
					Spot:               t.Spot,
					CheckpointS3URI:    t.CheckpointS3URI,
					ExperimentName:     t.ExperimentName,
					MLflowRunID:        t.MLflowRunID,
					MLflowExperimentID: t.MLflowExperimentID,
					ModelName:          t.ModelName,
					Env:                trainingPodEnv(cfg, t),
				}
				crdName, err := kc.SubmitTrainingJobCRD(ctx, namespace, t.ID, spec)
				if err != nil {
					log.Printf("training dispatch %s: submit crd: %v", t.ID, err)
					continue
				}
				if err := st.SetTrainingJobCRD(ctx, t.ID, crdName); err != nil {
					log.Printf("training dispatch %s: set crd name: %v", t.ID, err)
				}
			}
		}
	}
}

// runTrainingReconcileLoop 对账循环：TrainingJob CRD status → PG 状态机，
// 成功时从 MLflow 回填 checkpoint / 模型版本，失败时按 2^attempt 退避自动重试。
func runTrainingReconcileLoop(ctx context.Context, st store.Store, kc *k8s.Client, ml *mlflow.Client, namespace string) {
	log.Println("training reconcile loop started")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("training reconcile loop stopped")
			return
		case <-ticker.C:
			// P1-07：先收尾已请求取消但未终态的任务（清理 K8s 资源成功后才置 Cancelled）
			cancelling, err := st.ListCancellingTrainingJobs(ctx, 50)
			if err != nil {
				log.Printf("training reconcile: list cancelling: %v", err)
			}
			for _, t := range cancelling {
				if err := kc.DeleteTrainingJobResources(ctx, namespace, t.ID); err != nil {
					log.Printf("training cancel reconcile %s: cleanup: %v", t.ID, err)
					continue
				}
				if _, err := st.UpdateTrainingJobStatus(ctx, t.ID, model.PhaseCancelled, "cancelled by user"); err != nil {
					log.Printf("training cancel reconcile %s: mark cancelled: %v", t.ID, err)
				}
			}
			crds, err := kc.ListTrainingJobCRDs(ctx, namespace)
			if err != nil {
				log.Printf("training reconcile: list crds: %v", err)
				continue
			}
			for i := range crds {
				tj := &crds[i]
				id := k8s.TrainingIDOf(tj)
				if id == "" {
					continue
				}
				t, err := st.GetTrainingJob(ctx, id)
				if err != nil {
					continue
				}
				if t.CancelRequested && !t.Phase.IsTerminal() {
					continue // 取消收尾由上方 ListCancellingTrainingJobs 负责，禁止继续推进正常状态
				}
				// PG 已终态：Failed 且仍有重试预算时按退避自动重试（清理旧资源 → 重置 Pending）
				if t.Phase.IsTerminal() {
					if t.Phase == model.PhaseFailed && t.Attempt <= t.BackoffLimit {
						backoff := util.Backoff(int(t.Attempt))
						if time.Since(t.UpdatedAt) >= backoff {
							if err := kc.DeleteTrainingJobResources(ctx, namespace, id); err != nil {
								log.Printf("training auto-retry %s: cleanup: %v", id, err)
								continue
							}
							if err := st.ResetTrainingJobForAutoRetry(ctx, id); err != nil {
								log.Printf("training auto-retry %s: reset: %v", id, err)
							} else {
								log.Printf("training auto-retry %s: attempt=%d/%d, requeued", id, t.Attempt, t.BackoffLimit)
							}
						}
					}
					continue
				}
				crdPhase := model.Phase(tj.Status.Phase)
				switch crdPhase {
				case model.PhaseRunning:
					if _, err := st.UpdateTrainingJobStatus(ctx, id, model.PhaseRunning, tj.Status.Message); err != nil {
						log.Printf("training reconcile %s: update running: %v", id, err)
					}
				case model.PhaseSucceeded:
					changed, err := st.UpdateTrainingJobStatus(ctx, id, model.PhaseSucceeded, tj.Status.Message)
					if err != nil {
						log.Printf("training reconcile %s: update succeeded: %v", id, err)
						continue
					}
					if changed {
						fillTrainingArtifacts(ctx, st, ml, t)
					}
				case model.PhaseFailed, model.PhaseTimedOut:
					if _, err := st.UpdateTrainingJobStatus(ctx, id, crdPhase, tj.Status.Message); err != nil {
						log.Printf("training reconcile %s: update %s: %v", id, crdPhase, err)
					}
				}
			}
		}
	}
}

// fillTrainingArtifacts 训练成功后从 MLflow 回填 checkpoint URI 与注册模型版本
func fillTrainingArtifacts(ctx context.Context, st store.Store, ml *mlflow.Client, t *model.TrainingJob) {
	if ml == nil || t.MLflowRunID == "" {
		return
	}
	checkpointURI := ""
	if run, err := ml.GetRun(ctx, t.MLflowRunID); err == nil {
		checkpointURI = run.Params["checkpoint_uri"]
	} else {
		log.Printf("training artifacts %s: get mlflow run: %v", t.ID, err)
	}
	modelName, modelVersion := t.ModelName, ""
	versions, err := ml.SearchModelVersions(ctx, fmt.Sprintf("run_id='%s'", t.MLflowRunID), 10)
	if err == nil && len(versions) > 0 {
		modelName = versions[0].Name
		modelVersion = versions[0].Version
	} else if err != nil {
		log.Printf("training artifacts %s: search model versions: %v", t.ID, err)
	}
	if checkpointURI != "" || modelVersion != "" {
		if err := st.UpdateTrainingJobArtifacts(ctx, t.ID, checkpointURI, modelName, modelVersion); err != nil {
			log.Printf("training artifacts %s: update pg: %v", t.ID, err)
		}
	}
}

// runPipelineLoop 每 2s 驱动非终态流水线推进四个步骤（data_prepare → train → evaluate → register）。
// 组件级重试由 Task/TrainingJob 自身 backoff 负责；流水线级失败后可通过 retry API 整体重跑。
func runPipelineLoop(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue, registrar ModelRegistrar) {
	log.Println("pipeline loop started")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("pipeline loop stopped")
			return
		case <-ticker.C:
			pipelines, err := st.ListActivePipelines(ctx, 20)
			if err != nil {
				log.Printf("pipeline loop: list active: %v", err)
				continue
			}
			for _, p := range pipelines {
				drivePipeline(ctx, st, cfg, ml, q, p, registrar)
			}
		}
	}
}

func drivePipeline(ctx context.Context, st store.Store, cfg *config.Config, ml *mlflow.Client, q *queue.Queue, p *model.Pipeline, registrar ModelRegistrar) {
	switch p.Phase {
	case model.PhasePending:
		p.Phase = model.PhaseRunning
		p.CurrentStep = model.PipelineStepDataPrepare
		p.Message = ""
		if err := st.UpdatePipeline(ctx, p); err != nil {
			log.Printf("pipeline %s: start: %v", p.ID, err)
		}
		return
	case model.PhaseRunning:
	default:
		return
	}

	switch p.CurrentStep {
	case model.PipelineStepDataPrepare:
		if p.DataTaskID == "" {
			taskID := fmt.Sprintf("%s-prep-%d", p.ID, p.Attempt)
			task := &model.Task{
				ID:    taskID,
				Image: p.Image,
				// prepare_dataset.py 通过训练镜像入口分发（train.py 识别首参）
				Command:        []string{"prepare_dataset.py", "--endpoint", cfg.Minio.PodEndpoint, "--require-upload"},
				TimeoutSeconds: 600,
				BackoffLimit:   1,
				Submitter:      p.Submitter,
				Labels:         map[string]string{"pipeline": p.ID, "step": "data_prepare"},
				Phase:          model.PhasePending,
			}
			if _, err := st.Submit(ctx, task); err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "submit data prepare task: "+err.Error())
				return
			}
			if q != nil {
				if err := q.Push(ctx, taskID); err != nil {
					log.Printf("pipeline %s: enqueue data task %s: %v", p.ID, taskID, err)
				}
			}
			p.DataTaskID = taskID
			if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Running", "submitted data prepare task "+taskID); err != nil {
				log.Printf("pipeline %s: save data task id: %v", p.ID, err)
			}
			return
		}
		t, err := st.Get(ctx, p.DataTaskID)
		if err != nil {
			log.Printf("pipeline %s: get data task %s: %v", p.ID, p.DataTaskID, err)
			return
		}
		switch t.Phase {
		case model.PhaseSucceeded:
			step := p.CurrentStep
			p.CurrentStep = model.PipelineStepTrain
			if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded", "dataset prepared by task "+p.DataTaskID); err != nil {
				log.Printf("pipeline %s: advance to train: %v", p.ID, err)
			}
		case model.PhaseFailed, model.PhaseTimedOut, model.PhaseCancelled:
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("data prepare task %s %s: %s", p.DataTaskID, t.Phase, t.Message))
		}

	case model.PipelineStepTrain:
		if p.TrainJobID == "" {
			if ml == nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
				return
			}
			exp, err := ml.GetOrCreateExperiment(ctx, p.ExperimentName)
			if err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow experiment: "+err.Error())
				return
			}
			runName := p.Name
			if runName == "" {
				runName = p.ID
			}
			runID, err := ml.CreateRun(ctx, exp.ExperimentID, runName+"-train", map[string]string{
				"pipeline_id": p.ID,
				"submitter":   p.Submitter,
				"workers":     strconv.Itoa(p.Workers),
			})
			if err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "mlflow create run: "+err.Error())
				return
			}
			trainID := fmt.Sprintf("%s-train-%d", p.ID, p.Attempt)
			tj := &model.TrainingJob{
				ID: trainID, Name: runName + "-train", Image: p.Image, Config: p.Config,
				Workers: p.Workers, TimeoutSeconds: p.TimeoutSeconds, BackoffLimit: p.BackoffLimit,
				ExperimentName: p.ExperimentName, MLflowExperimentID: exp.ExperimentID,
				MLflowRunID: runID, Phase: model.PhasePending, Submitter: p.Submitter,
			}
			if err := st.CreateTrainingJob(ctx, tj); err != nil {
				failPipeline(ctx, st, p, p.CurrentStep, "create training job: "+err.Error())
				return
			}
			p.TrainJobID = trainID
			p.MLflowRunID = runID
			if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Running",
				fmt.Sprintf("submitted training job %s (run %s)", trainID, runID)); err != nil {
				log.Printf("pipeline %s: save train job id: %v", p.ID, err)
			}
			return
		}
		tj, err := st.GetTrainingJob(ctx, p.TrainJobID)
		if err != nil {
			log.Printf("pipeline %s: get train job %s: %v", p.ID, p.TrainJobID, err)
			return
		}
		switch tj.Phase {
		case model.PhaseSucceeded:
			step := p.CurrentStep
			p.CurrentStep = model.PipelineStepEvaluate
			if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded",
				"training succeeded, model artifact logged to run "+p.MLflowRunID); err != nil {
				log.Printf("pipeline %s: advance to evaluate: %v", p.ID, err)
			}
		case model.PhaseFailed, model.PhaseTimedOut, model.PhaseCancelled:
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("training job %s %s: %s", p.TrainJobID, tj.Phase, tj.Message))
		}

	case model.PipelineStepEvaluate:
		if ml == nil {
			failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
			return
		}
		run, err := ml.GetRun(ctx, p.MLflowRunID)
		if err != nil {
			failPipeline(ctx, st, p, p.CurrentStep, "get mlflow run: "+err.Error())
			return
		}
		score, ok := run.Metrics["val_accuracy"]
		if !ok {
			// 缺指标不能默认为 0 后按阈值失败/通过：明确判定评测门禁失败（审计 P1-5）
			failPipeline(ctx, st, p, p.CurrentStep, "eval gate failed: metric val_accuracy missing from mlflow run")
			return
		}
		p.EvalScore = score
		if score < p.MinAccuracy {
			failPipeline(ctx, st, p, p.CurrentStep,
				fmt.Sprintf("eval gate failed: val_accuracy=%.4f < threshold=%.2f", score, p.MinAccuracy))
			return
		}
		step := p.CurrentStep
		p.CurrentStep = model.PipelineStepRegister
		if err := st.AdvancePipelineStep(ctx, p, step, "Succeeded",
			fmt.Sprintf("eval gate passed: val_accuracy=%.4f >= %.2f", score, p.MinAccuracy)); err != nil {
			log.Printf("pipeline %s: advance to register: %v", p.ID, err)
		}

	case model.PipelineStepRegister:
		if ml == nil {
			failPipeline(ctx, st, p, p.CurrentStep, "mlflow unavailable")
			return
		}
		// 幂等检查：若该 Run 已注册过模型版本（并发对账重跑），直接复用
		if existing, searchErr := ml.SearchModelVersions(ctx,
			fmt.Sprintf("run_id='%s'", p.MLflowRunID), 10); searchErr == nil {
			for _, v := range existing {
				if v.Name == p.ModelName {
					p.ModelVersion = v.Version
					p.Phase = model.PhaseSucceeded
					p.Message = fmt.Sprintf("model %s version %s already registered (reused, val_accuracy=%.4f)",
						p.ModelName, v.Version, p.EvalScore)
					if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Succeeded", p.Message); err != nil {
						log.Printf("pipeline %s: finish (reuse): %v", p.ID, err)
					}
					log.Printf("pipeline %s succeeded (reused existing version): %s", p.ID, p.Message)
					return
				}
			}
		}
		desc := fmt.Sprintf("pipeline %s eval val_accuracy=%.4f", p.ID, p.EvalScore)
		var (
			mvVersion string
			err       error
		)
		if registrar != nil {
			// 优先走 modelasset-service gRPC 注册（服务间调用，统一模型资产领域入口）
			mvVersion, err = registrar(ctx, p.ModelName, p.MLflowRunID, "", desc)
			if err != nil {
				log.Printf("pipeline %s: modelasset grpc register failed, fallback to direct MLflow: %v", p.ID, err)
				var mv *mlflow.ModelVersion
				mv, err = ml.CreateModelVersion(ctx, p.ModelName, p.MLflowRunID, "", desc)
				if err == nil && mv != nil {
					mvVersion = mv.Version
				}
			}
		} else {
			var mv *mlflow.ModelVersion
			mv, err = ml.CreateModelVersion(ctx, p.ModelName, p.MLflowRunID, "", desc)
			if err == nil && mv != nil {
				mvVersion = mv.Version
			}
		}
		if err != nil {
			failPipeline(ctx, st, p, p.CurrentStep, "register model: "+err.Error())
			return
		}
		// 固化训练镜像到 MLflow Run 标签（部署时校验一致性）
		if p.Image != "" {
			if err := ml.SetRunTag(ctx, p.MLflowRunID, "training_image", p.Image); err != nil {
				log.Printf("pipeline %s: set training_image tag: %v", p.ID, err)
			}
		}
		p.ModelVersion = mvVersion
		p.Phase = model.PhaseSucceeded
		p.Message = fmt.Sprintf("model %s version %s registered (val_accuracy=%.4f)",
			p.ModelName, mvVersion, p.EvalScore)
		if err := st.AdvancePipelineStep(ctx, p, p.CurrentStep, "Succeeded", p.Message); err != nil {
			log.Printf("pipeline %s: finish: %v", p.ID, err)
		}
		log.Printf("pipeline %s succeeded: %s", p.ID, p.Message)
	}
}

func failPipeline(ctx context.Context, st store.Store, p *model.Pipeline, step, msg string) {
	p.Phase = model.PhaseFailed
	p.Message = msg
	if step != "" {
		if err := st.AdvancePipelineStep(ctx, p, step, "Failed", msg); err != nil {
			log.Printf("pipeline %s: mark failed: %v", p.ID, err)
		}
	} else if err := st.UpdatePipeline(ctx, p); err != nil {
		log.Printf("pipeline %s: mark failed: %v", p.ID, err)
	}
	log.Printf("pipeline %s failed at %s: %s", p.ID, step, msg)
}
