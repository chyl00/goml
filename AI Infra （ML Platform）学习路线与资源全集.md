# AI Infra （ML Platform）学习路线与资源全集

\*\*职业目标：\*\*Backend Engineer → ML Platform Engineer → AI Infrastructure Engineer

\*\*学习投入：\*\*每天 6–8 小时，以项目交付为验收标准

\*\*学习策略：\*\*先掌握系统骨架与全局视野，再深入底层原理与性能优化；同类工具先深入一种；优先官方文档

# 总体路线与求职里程碑

整体遵循「通用云原生底座 → ML 工作负载 → LLM 推理 → GPU 基础设施 → 底层系统优化」的递进路径。五个阶段的项目共用一套代码仓库与 CRD 体系（Task → TrainingJob → InferenceService 逐步扩展），最终串联为一套完整的端到端 AI 算力平台作品集。

| 阶段 | 核心方向          | 项目交付                    | 技术演进主线                     |
| -- | ------------- | ----------------------- | -------------------------- |
| A  | 通用计算平台        | Mini Compute Platform   | 容器、集群、控制器与平台工程，完成后端到云原生的转型 |
| B  | ML 工作负载平台     | Mini ML Platform        | 训练工作流（含分布式）、实验管理与模型资产管理    |
| C  | LLM 推理平台      | Mini Inference Platform | 大模型推理服务、请求路由、弹性伸缩与性能监控     |
| D  | GPU 基础设施      | GPU Scheduling Platform | GPU 资源管理、队列调度、共享隔离与全链路监控   |
| E  | 核心 AI Systems | 性能分析与优化项目               | GPU 计算、通信、Kernel 与推理性能优化   |

**求职里程碑**（不必等全部学完再投递）：

- 完成 A+B：可投递云原生平台工程师、初级 ML 平台工程师
- 完成 A+B+C：可投递 ML 平台工程师、推理平台工程师
- 完成 A+B+C+D：可投递 AI Infra 工程师、GPU 平台工程师
- 全阶段完成：可冲击高级 AI Infra 工程师、推理优化工程师                |

# 阶段 A：通用计算平台

## 阶段目标与核心能力

从普通后端开发转向云原生平台开发：理解如何用 Kubernetes 管理计算资源、用 Controller 自动化管理任务，构建具备基本生产能力的通用计算平台。核心能力：Linux 系统与网络、Go 后端与并发、容器技术、K8s 集群管理、CRD + Controller 二次开发、任务状态机设计、可观测性与生产工程。

## 技术清单

- \*\*A1 Linux 与系统基础：\*\*进程/线程、调度与上下文切换、虚拟内存、用户态/内核态、文件描述符与 I/O、Signal、IPC；Mutex/Semaphore/条件变量、竞态与死锁、原子操作；TCP/UDP、握手挥手、DNS、HTTP/HTTPS、Socket、路由、NAT、负载均衡；ps/top/htop、free、vmstat、iostat、lsof、ss、strace 等工具
- \*\*A2 Go 后端开发：\*\*切片/Map/结构体/接口/错误处理/泛型基础；Goroutine、Channel、Select、Context、WaitGroup、Worker Pool、优雅关停、超时取消；HTTP Server、REST API、中间件、配置管理、数据库访问、单元/集成测试；gRPC 基础（AI 平台内部通信主流协议）
- \*\*A3 Docker 与容器：\*\*镜像分层、生命周期、Dockerfile、多阶段构建；Namespace、Cgroups、容器运行时、OCI 基础；Bridge 网络、端口映射、Volume、数据持久化；CPU/内存限制与容器监控
- \*\*A4 Kubernetes：\*\*核心架构（API Server、etcd、Scheduler、Kubelet、CNI/CSI/CRI）；Pod、Deployment、StatefulSet、DaemonSet、Job、CronJob、Service、Ingress、ConfigMap/Secret、PV/PVC；Requests/Limits、ResourceQuota、亲和性、污点容忍；kubectl、RBAC、Helm、集群排障；补充 CSI 与 StorageClass、共享存储基础
- \*\*A5 平台开发：\*\*REST API 设计与鉴权、PostgreSQL 事务、Redis 基础；任务生命周期、状态机、任务队列、并发限制、重试退避、超时取消、幂等性；client-go、CRD、Reconciliation、Informer、Workqueue、OwnerReference、Finalizer、Kubebuilder、Operator 模式
- \*\*A6 监控与生产工程：\*\*Prometheus、PromQL、Grafana、Exporter、Alertmanager；结构化日志与聚合查询；就绪/存活探针、优雅关停、熔断与高可用基础；Git、CI/CD、自动化测试、Helm 部署、排障文档

\*\*实操环境（本阶段第一个动作）：\*\*本地 K8s 集群首选 [kind](https://kind.sigs.k8s.io/)（K8s 官方 SIG 项目，用 Docker 起多节点集群，Controller 开发调试最方便）；备选 [minikube](https://minikube.sigs.k8s.io/docs/)（单机一体化）或 [k3s](https://k3s.io/)（轻量，适合长期运行）。GPU 实操直接在现有 3×3090 机器上装 k3s 或 kubeadm 单节点集群。

\*\*阶段 A 末尾前置 GPU 入门：\*\*NVIDIA Driver + Container Toolkit + Device Plugin + 单卡调度 + DCGM 基础监控，让后续 B/C 阶段的训练与推理直接跑在 GPU 上（资源见阶段 D 表格）。

## 项目交付：Mini Compute Platform

1. Go REST API：任务创建、查询、取消、超时、重试、并发限制；PostgreSQL 持久化任务状态机
2. Worker Pool 执行引擎，Docker 封装，部署到 K8s，用原生 Job 执行计算任务
3. 自定义 Task CRD + Task Controller，自动创建管理 Job 并同步任务状态
4. Prometheus 指标 + Grafana 大盘；CI/CD 自动测试、构建与部署
5. 输出架构文档与故障排查手册

\*\*完成标准：\*\*独立开发运行在 K8s 上的任务管理平台，讲清 API、数据库、Controller、Job、调度与状态管理的联动关系。

## 学习资源

| 模块               | 资源（点击直达）                                                                                                                                                                                                                                                                                                                                                     |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 本地集群（第一步）        | - [kind](https://kind.sigs.k8s.io/)：Docker 起多节点 K8s 集群，Controller 开发调试首选<br>- [minikube](https://minikube.sigs.k8s.io/docs/) / [k3s](https://k3s.io/)：单机一体化 / 轻量长期运行备选                                                                                                                                                                                       |
| Linux / 操作系统     | - [Operating Systems: Three Easy Pieces（OSTEP）](https://pages.cs.wisc.edu/~remzi/OSTEP/)：免费英文电子书，进程/虚拟化/并发三大主线，A 阶段首选<br>- [CSAPP 官网](https://csapp.cs.cmu.edu/)：《深入理解计算机系统》配套实验（Lab）与讲义<br>- [The Linux Programming Interface 官网](https://man7.org/tlpi/)：Linux 系统编程权威参考书，含章节目录与示例代码<br>- [Linux man pages](https://man7.org/linux/man-pages/)：系统调用与命令的权威手册 |
| Go 语言            | - [Go 官方文档](https://go.dev/doc/) 与 [A Tour of Go](https://go.dev/tour/)：入门主线<br>- [Go by Example](https://gobyexample.com/)：按场景的可运行示例，适合快速复习<br>- [极客兔兔「7 天用 Go 从零实现」系列](https://geektutu.com/post/gee.html)：中文博客，手写 Web 框架/缓存/ORM，工程感强                                                                                                                      |
| Docker           | - [Docker 官方文档](https://docs.docker.com/)：重点读 Build、Storage、Networking 与 Resource constraints 章节                                                                                                                                                                                                                                                             |
| Kubernetes       | - [Kubernetes 官方文档](https://kubernetes.io/docs/)：Concepts + Tasks 为主线<br>- [Kubernetes in Action, 2nd Edition（Manning）](https://www.manning.com/books/kubernetes-in-action-second-edition)：系统入门书籍<br>- [极客时间](https://time.geekbang.org/)：张磊《深入剖析 Kubernetes》专栏（站内搜索专栏名），中文进阶首选<br>- [ArthurChiao 博客](https://arthurchiao.art/)：K8s 网络、调度、BPF 等硬核长文，中英双语     |
| CRD / Controller | - [Kubebuilder Book](https://book.kubebuilder.io/)：Operator 开发官方教程，含 CronJob 实战<br>- [controller-runtime](https://github.com/kubernetes-sigs/controller-runtime) 与 [sample-controller](https://github.com/kubernetes/sample-controller)：官方控制器示例，理解 Informer/Workqueue 必读<br>- [client-go](https://github.com/kubernetes/client-go)：官方客户端库与 examples 目录       |
| 后端与存储            | - [Designing Data-Intensive Applications（DDIA）官网](https://dataintensive.net/)：分布式系统与存储经典<br>- [PostgreSQL 官方文档](https://www.postgresql.org/docs/)、[gRPC 官方文档](https://grpc.io/docs/)<br>- [Redis 官方文档](https://redis.io/docs/latest/)：缓存与任务队列基础                                                                                                              |
| 可观测性             | - [Prometheus 官方文档](https://prometheus.io/docs/)（重点 PromQL 与 Exporter 开发）<br>- [Grafana 官方文档](https://grafana.com/docs/)：Dashboard 与告警配置                                                                                                                                                                                                                     |
| 工程交付             | - [Helm 官方文档](https://helm.sh/docs/)：Chart 结构与模板语法，平台部署标配<br>- [GitHub Actions 官方文档](https://docs.github.com/en/actions)：CI/CD 工作流与 self-hosted runner                                                                                                                                                                                                       |

# 阶段 B：ML 工作负载平台

## 阶段目标与核心能力

在通用计算平台之上扩展机器学习能力：理解训练任务执行、实验追踪与模型资产管理，重点是**从单卡训练升级到分布式训练平台**——工业界 ML 平台的核心价值就是调度分布式训练任务。核心能力：读懂并工程化改造训练代码、容器化并提交训练作业、追踪实验与模型版本、掌握 DDP 分布式训练与平台调度方式。

## 技术清单

- \*\*B1 Python ML 工程：\*\*虚拟环境、pip/uv、包管理；NumPy、Pandas、Matplotlib、Jupyter。定位：不做算法研究，能读懂、运行、改造训练代码即可
- \*\*B2 PyTorch 训练工程：\*\*Tensor、Autograd、nn.Module、Dataset/DataLoader、损失与优化器；训练循环、验证评估、GPU 训练、Checkpoint 保存加载、训练配置化；**分布式训练（核心）**：DDP 数据并行原理与启动方式、多机多卡资源要求、torch.distributed 通信原语、Gang 调度概念（所有 Pod 同时启动才能训练）
- \*\*B3 MLflow：\*\*Experiment/Run、参数指标产物、实验对比；Model Registry、版本与生命周期；Tracking Server 部署、PostgreSQL Backend、S3/MinIO Artifact Store、平台 API 集成；LLM 实验追踪与 Prompt 管理
- \*\*B4 工作流编排：\*\*数据准备 → 训练 → 评估 → 注册的流水线依赖、状态与重试；优先吃透 Airflow（DAG、KubernetesPodOperator），了解 Kubeflow Pipelines / Argo Workflows 概念即可
- \*\*B5 平台集成与存储：\*\*TrainingJob CRD + Training Controller、训练容器与配置管理；数据集/Checkpoint/模型产物对接 MinIO（S3 API）；训练日志与指标全链路追踪

## 项目交付：Mini ML Platform

1. 提交 PyTorch 单卡/分布式训练任务（K8s Job 执行），训练配置化，支持日志查看、失败重试、Checkpoint 续训
2. 集成 MLflow：自动记录参数、指标、产物，支持实验对比与模型注册、版本查询
3. 对接 MinIO：数据集、Checkpoint 与模型文件统一对象存储
4. 统一 API 管理训练任务与模型元数据，复用阶段 A 的 Controller、监控与 CI/CD 底座

\*\*完成标准：\*\*跑通「任务提交 → 分布式训练 → 实验追踪 → 模型注册」完整闭环。

## 学习资源

| 模块               | 资源（点击直达）                                                                                                                                                                                                                                                                                           |
| ---------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Python / PyTorch | - [PyTorch 官方教程](https://pytorch.org/tutorials/)：Learn the Basics → 训练全流程<br>- [动手学深度学习（中文版）](https://zh.d2l.ai/)：李沐等，免费电子书 + 视频 + 可运行代码<br>- [pytorch/examples](https://github.com/pytorch/examples)：官方训练示例集，工程化改造的素材                                                                             |
| 模型与数据生态          | - [HF Transformers 文档](https://huggingface.co/docs/transformers) 与 [Datasets 文档](https://huggingface.co/docs/datasets)：模型加载与数据集处理的标准入口<br>- [HF-Mirror 国内镜像](https://hf-mirror.com/)：设置环境变量 HF\_ENDPOINT=<https://hf\\-mirror\\.com> 即可加速模型/数据集下载                                                  |
| 分布式训练            | - [PyTorch Distributed 官方文档](https://docs.pytorch.org/docs/stable/distributed.html)：DDP/FSDP 与通信原语权威参考<br>- [HF Ultra-Scale Playbook](https://huggingface.co/spaces/nanotron/ultrascale-playbook)：512 卡实测的大模型训练扩展指南，交互式长文；[社区中文版](https://huggingface.co/spaces/Gantrol/ultrascale-playbook-zh-cn) |
| MLflow           | - [MLflow 官方文档](https://mlflow.org/docs/latest/)：Tracking → Model Registry → LLM Tracking                                                                                                                                                                                                          |
| 工作流编排            | - [Airflow 官方文档](https://airflow.apache.org/docs/)：重点 DAG 与 KubernetesPodOperator<br>- [Argo Workflows](https://github.com/argoproj/argo-workflows)：K8s 原生工作流，对比理解用                                                                                                                                |
| K8s 训练编排         | - [Kubeflow Training Operator](https://github.com/kubeflow/training-operator)：PyTorchJob 分布式训练编排的工业标准实现，源码值得精读<br>- [Kubeflow 官方文档](https://www.kubeflow.org/docs/)：理解 ML 平台组件全景                                                                                                                   |
| 存储               | - [MinIO 官方文档](https://min.io/docs/)：部署与 S3 API 对接                                                                                                                                                                                                                                                 |
| 中文实战仓库           | - [Datawhale self-llm](https://github.com/datawhalechina/self-llm)：开源大模型食用指南，训练/微调/部署全流程中文教程<br>- [llm-action](https://github.com/liguodongiot/llm-action)：中文大模型工程实战，覆盖训练、微调、推理、压缩全链路                                                                                                              |

# 阶段 C：LLM 推理平台

## 阶段目标与核心能力

从训练负载转向在线推理：理解 LLM 部署、批处理、流量路由与性能监控，构建生产级推理服务平台。核心能力：独立部署开源 LLM、理解推理引擎核心机制（连续批处理/KV Cache）、请求路由与弹性伸缩、推理全链路监控、推理平台控制面开发。

## 技术清单

- \*\*C1 LLM 推理基础：\*\*Transformer、Self-Attention、Tokenizer、上下文长度；Prefill/Decode、自回归生成、Temperature/Top-K/Top-P；核心指标 TTFT、TPOT、Token 吞吐、QPS、并发、GPU/显存利用率
- \*\*C2 推理引擎：\*\*主学 vLLM（架构、OpenAI 兼容 API、Continuous Batching、PagedAttention、KV Cache、前缀缓存、张量并行、量化与投机解码基础、配置调优、原生指标）；再对比 SGLang（RadixAttention、结构化生成）；了解 Triton Inference Server、TensorRT-LLM 概念。学习顺序：连续批处理与 PagedAttention → 前缀缓存 → 量化 → 张量并行 → 投机解码
- \*\*C3 推理服务工程：\*\*模型生命周期、请求队列、流式响应（SSE）、超时取消、并发控制；健康检查、滚动更新、灰度基础；多模型服务与显存复用、模型热加载；基于 QPS/显存/延迟的自定义 HPA
- \*\*C4 请求路由与网关：\*\*HTTP/Streaming、反向代理（Nginx/Envoy 基础）；推理网关职责：统一鉴权、限流熔断、流量路由、负载均衡、多模型统一 API 适配
- \*\*C5 监控与成本：\*\*请求队列长度、TTFT/TPOT/吞吐/错误率 + GPU/显存/KV Cache 指标的 Prometheus + Grafana 大盘；闲时缩容、模型规格选型、资源复用等成本优化
- \*\*C6 平台控制面：\*\*InferenceService CRD + 部署 Controller、模型配置与版本管理、端点管理、扩缩容配置、请求日志与推理指标

## 项目交付：Mini Inference Platform

1. vLLM 部署开源 LLM，提供 OpenAI 兼容 API 与流式生成，模型部署配置化、版本管理、多模型服务
2. 推理网关：请求路由、负载均衡、并发限制与鉴权
3. 基于显存/延迟的弹性伸缩；健康检查、故障恢复与滚动更新
4. 采集 TTFT、TPOT、吞吐、GPU 指标并搭建 Grafana 大盘
5. InferenceService CRD + Controller，实现推理服务声明式管理

\*\*完成标准：\*\*独立部署生产级 LLM 推理服务，并构建模型管理、请求路由、性能监控与服务治理的完整平台。

## 学习资源

| 模块         | 资源（点击直达）                                                                                                                                                                                                                                                                                                                                                                                                          |
| ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| LLM 基础     | - [The Illustrated Transformer](https://jalammar.github.io/illustrated-transformer/)：图解 Transformer 经典博客<br>- [Hugging Face LLM Course](https://huggingface.co/learn/llm-course)：免费系统课程，覆盖 Transformer 到部署<br>- [karpathy/nanoGPT](https://github.com/karpathy/nanoGPT)：最小可训练 GPT 实现，配套「Let's build GPT」视频（作者 YouTube 频道）<br>- [Stanford CS336](https://cs336.stanford.edu/)：从零构建语言模型，作业含 Systems 性能剖析与优化，讲义作业全公开 |
| vLLM（主学）   | - [vLLM 官方文档](https://docs.vllm.ai/) 与 [源码仓库](https://github.com/vllm-project/vllm)（含 benchmarks 压测脚本）<br>- [vLLM 官方博客](https://blog.vllm.ai/)：性能优化与新特性第一手解读<br>- [PagedAttention 论文（SOSP 2023）](https://arxiv.org/abs/2309.06180)：理解 KV Cache 分页管理必读                                                                                                                                                             |
| SGLang（对比） | - [SGLang 官方文档](https://docs.sglang.ai/) 与 [源码仓库](https://github.com/sgl-project/sglang)<br>- [LMSYS 博客](https://lmsys.org/blog/)：RadixAttention 等机制的原始出处                                                                                                                                                                                                                                                         |
| 其他引擎（了解）   | - [Triton Inference Server](https://github.com/triton-inference-server/server)、[TensorRT-LLM](https://github.com/NVIDIA/TensorRT-LLM)、[HF TGI](https://github.com/huggingface/text-generation-inference)：对比架构与适用场景                                                                                                                                                                                                |
| 网关与路由      | - [Nginx 官方文档](https://nginx.org/en/docs/)、[Envoy 官方文档](https://www.envoyproxy.io/docs/envoy/latest/)：反向代理、负载均衡与流式转发                                                                                                                                                                                                                                                                                              |
| 压测与实验模型    | - [guidellm](https://github.com/vllm-project/guidellm)：vLLM 官方压测评估工具，模拟真实负载并输出 TTFT/TPOT/吞吐报告<br>- [vLLM Benchmark CLI](https://docs.vllm.ai/en/latest/benchmarking/cli/)：引擎自带压测入口<br>- 实验模型建议：3090 24GB 单卡 BF16 可跑 7–8B（如 [Qwen2.5-7B-Instruct](https://huggingface.co/Qwen/Qwen2.5-7B-Instruct)），显存紧张用 AWQ 4bit；双卡 TP=2 可实验 14B 级模型                                                                             |
| 中文实战       | - [llm-action](https://github.com/liguodongiot/llm-action)：推理部署与压测章节可直接对照实操<br>- [self-llm](https://github.com/datawhalechina/self-llm)：各开源模型的 vLLM 部署教程                                                                                                                                                                                                                                                          |

# 阶段 D：GPU 基础设施

## 阶段目标与核心能力

从通用 K8s 资源管理深入到 GPU 算力管理：理解 GPU 在 K8s 中的发现、分配、监控与调度，构建企业级 GPU 调度平台。核心能力：GPU 硬件与资源模型、Device Plugin/GPU Operator 部署运维排障、队列调度与多租户配额、GPU 共享方案选型、全链路监控。

## 技术清单

- \*\*D1 GPU 硬件基础：\*\*SM、CUDA Core/Tensor Core、VRAM/HBM、PCIe/NVLink/NVSwitch、显存带宽、计算能力；不同代际 GPU（Ampere/Hopper/Blackwell）选型差异
- \*\*D2 NVIDIA 软件栈：\*\*Driver、CUDA Toolkit 基础、Container Toolkit、nvidia-smi、NVML、Device Plugin、GPU Operator、DCGM
- \*\*D3 K8s GPU 管理：\*\*Extended Resources、Device Plugin 资源上报与分配机制、GPU Requests/Limits、节点标签与亲和性、GPU 节点排障
- \*\*D4 GPU Operator：\*\*驱动自动安装升级、Device Plugin/Toolkit/DCGM Exporter 组件、GPU Feature Discovery 自动打标、故障检测与节点驱逐、CRD 与运维排障
- \*\*D5 调度与队列：\*\*K8s Scheduling Framework（Filter/Score/Reserve/Bind）；资源碎片、拓扑感知、配额、公平调度、优先级、抢占、Gang 调度；主学 Kueue（Workload/ClusterQueue/LocalQueue/ResourceFlavor，K8s 原生多租户队列），了解 Volcano（批量与 Gang 调度，适合大规模训练）
- \*\*D6 共享与虚拟化：\*\*Time-Slicing（时间分片，轻量）、MPS（多进程服务，显存分区）、MIG（硬件隔离，强隔离）的适用场景与隔离边界；多租户管理
- \*\*D7 GPU 监控：\*\*DCGM Exporter + NVML；利用率、显存、温度、功耗、ECC/XID 错误、PCIe/NVLink 指标；接入 Prometheus + Grafana 集群大盘与告警

## 项目交付：GPU Scheduling Platform

1. GPU 节点接入 K8s：Driver、Container Toolkit、Device Plugin 全链路；部署 GPU Operator 实现自动纳管与打标
2. 正常调度 GPU Job，支持 GPU 数量配置与节点亲和性
3. 部署 Kueue：集群/本地队列、资源配额、任务排队与优先级调度
4. DCGM Exporter + Grafana GPU 大盘：利用率与故障指标可视化
5. 实践 Time-Slicing/MPS 共享，验证复用效果与隔离边界；输出运维排障手册

\*\*完成标准：\*\*完整管理 GPU 节点、GPU 负载与多租户配额，讲清 GPU 分配、排队、调度与监控全流程。

## 学习资源

| 模块         | 资源（点击直达）                                                                                                                                                                                                                                                                                                      |
| ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| GPU 硬件与软件栈 | - [CUDA C++ Programming Guide](https://docs.nvidia.com/cuda/cuda-c-programming-guide/)：硬件模型与执行模型权威参考<br>- [NVIDIA Developer Blog](https://developer.nvidia.com/blog/)：GPU 架构、K8s GPU 管理与共享方案的第一手技术文章                                                                                                          |
| K8s GPU 管理 | - [NVIDIA k8s-device-plugin](https://github.com/NVIDIA/k8s-device-plugin)：README 含 Time-Slicing/MPS/MIG 完整配置说明<br>- [GPU Operator 官方文档](https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/) 与 [源码仓库](https://github.com/NVIDIA/gpu-operator)                                                |
| 调度与队列      | - [Kueue 官方文档](https://kueue.sigs.k8s.io/) 与 [源码仓库](https://github.com/kubernetes-sigs/kueue)<br>- [Volcano 官网](https://volcano.sh/) 与 [源码仓库](https://github.com/volcano-sh/volcano)<br>- [K8s Scheduling Framework](https://kubernetes.io/docs/concepts/scheduling-eviction/scheduling-framework/)：调度扩展点官方说明 |
| 共享与虚拟化     | - [NVIDIA MIG User Guide](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/)：MIG Profile 与配置权威文档<br>- [HAMi](https://github.com/Project-HAMi/HAMi)：CNCF 异构算力虚拟化项目，GPU 显存级共享的开源实现，选读                                                                                                                    |
| GPU 监控     | - [DCGM 官方文档](https://docs.nvidia.com/datacenter/dcgm/latest/) 与 [dcgm-exporter](https://github.com/NVIDIA/dcgm-exporter)：指标定义与 Grafana 大盘示例                                                                                                                                                                  |
| 故障排障       | - [NVIDIA XID Errors 官方文档](https://docs.nvidia.com/deploy/xid-errors/index.html)：GPU 错误码对照表，节点排障第一入口<br>- [GPU Debug Guidelines：GPU Node Triage](https://docs.nvidia.com/deploy/gpu-debug-guidelines/gpu-node-triage.html)：节点级故障定位官方方法论                                                                       |

# 阶段 E：核心 AI Systems

## 阶段目标与核心能力

从平台工程下沉到 AI 计算系统底层：理解 GPU 计算原理、多卡通信与性能瓶颈，掌握推理/训练的标准化性能分析与优化。学习以**平台上的真实瓶颈为切入点**：先用工具定位问题，再针对性学底层技术，避免与上层平台脱节。

## 技术清单

- \*\*E1 CUDA：\*\*Host/Device、Kernel、Thread/Block/Grid、Warp、SM；全局/共享/寄存器内存层次、内存合并、带宽与延迟；Kernel 启动、同步、原子操作、共享内存优化；Stream、Event、CUDA Graph
- \*\*E2 Triton Kernel：\*\*块级编程、JIT、Program ID、内存访问；Block Size、Occupancy、寄存器压力、算子融合；实战：向量加法 → 矩阵乘法 → Softmax/LayerNorm → Attention，并做基准测试；落地链路：手写 Kernel → 集成 PyTorch → 落地 vLLM
- \*\*E3 NCCL：\*\*AllReduce/AllGather/ReduceScatter 等集合通信原语；Ring/Tree 算法与开销分析；PCIe/NVLink/GPUDirect 拓扑；通信计算重叠与瓶颈定位
- \*\*E4 RDMA 与高速网络：\*\*InfiniBand/RoCE、Queue Pair、内存注册、零拷贝；GPUDirect RDMA；网络拓扑对集合通信的影响
- \*\*E5 性能分析：\*\*Nsight Systems（端到端时间线）+ Nsight Compute（Kernel 级剖析）+ PyTorch Profiler；标准流程：端到端时延拆解 → 定位瓶颈阶段（Prefill/Decode）→ 定位热点 Kernel → 判断计算/带宽瓶颈 → 定向优化
- \*\*E6 推理优化：\*\*分块 Prefill、前缀缓存、PD 分离；量化（FP16/BF16/FP8/INT8/INT4）、投机解码、Kernel 融合、CUDA Graph、张量/流水线并行；**torch.compile 编译优化（工程化性价比最高，重点掌握）**
- \*\*E7 分布式训练系统（认知补充）：\*\*DDP/FSDP 机制、DeepSpeed、Megatron-LM 的 DP/TP/PP 三维并行、分布式 Checkpoint、NCCL 集成与通信计算重叠

## 项目交付：性能分析与优化项目

1. \*\*基准：\*\*部署开源 LLM，测 TTFT/TPOT/吞吐/GPU 利用率/显存，建立性能基线
2. \*\*剖析：\*\*Nsight Systems 定位端到端瓶颈，Nsight Compute 拆解热点 Kernel 的计算/带宽瓶颈
3. \*\*优化：\*\*调 Batch/并发/量化/KV Cache 配置；对比引擎差异；写一个 Triton Kernel 做算子融合；应用 torch.compile 验证收益
4. \*\*交付：\*\*实验代码 + Benchmark 脚本 + Profiling 报告 + 优化前后对比数据 + 瓶颈分析文档

\*\*完成标准：\*\*独立完成 LLM 推理全链路性能分析，用实验验证优化手段的实际收益。

## 学习资源

| 模块             | 资源（点击直达）                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| CUDA           | - [CUDA C++ Programming Guide](https://docs.nvidia.com/cuda/cuda-c-programming-guide/) 与 [Best Practices Guide](https://docs.nvidia.com/cuda/cuda-c-best-practices-guide/)：编程与优化权威文档<br>- [《Programming Massively Parallel Processors》（PMPP，第 4 版）](https://shop.elsevier.com/books/catalog/isbn/9780323912310)：CUDA 教材经典，UIUC ECE408 课程用书（获取方式见通用书籍表）<br>- [NVIDIA/cuda-samples](https://github.com/NVIDIA/cuda-samples)：官方示例代码集<br>- [CUDA-Learn-Notes（LeetCUDA）](https://github.com/DefTruth/CUDA-Learn-Notes)：中文注释的 CUDA/Triton Kernel 面试级实战题库，含大量手写算子 |
| GPU MODE 社区    | - [gpu-mode/lectures](https://github.com/gpu-mode/lectures)：百余讲 GPU 编程系列课的代码与讲义（Triton、CUDA、量化、推理引擎源码共读）<br>- [gpu-mode/resource-stream](https://github.com/gpu-mode/resource-stream)：社区维护的 GPU 编程资料总索引（书/论文/博客/视频），Discord 社区入口见 README<br>- [GPU MODE YouTube 频道](https://www.youtube.com/@GPUMODE)：每周讲座录像                                                                                                                                                                                                                                               |
| Triton         | - [Triton 官网](https://triton-lang.org/)：官方 Tutorials 从向量加法到 Fused Attention 逐级实战<br>- [triton-lang/triton](https://github.com/triton-lang/triton)：源码与 python/tutorials 目录                                                                                                                                                                                                                                                                                                                                                                                  |
| FlashAttention | - [FlashAttention 论文](https://arxiv.org/abs/2205.14135)：IO 感知的注意力优化，与 PagedAttention 并列的推理必读工作<br>- [Dao-AILab/flash-attention](https://github.com/Dao-AILab/flash-attention)：官方实现，E2 Attention Kernel 实战的对照基准                                                                                                                                                                                                                                                                                                                                             |
| NCCL / RDMA    | - [NCCL 官方文档](https://docs.nvidia.com/deeplearning/nccl/)、[源码](https://github.com/NVIDIA/nccl) 与 [nccl-tests](https://github.com/NVIDIA/nccl-tests)（通信带宽实测工具）<br>- [RDMAmojo](https://www.rdmamojo.com/)：RDMA 概念与 verbs 编程的经典系列博客                                                                                                                                                                                                                                                                                                                          |
| 性能分析           | - [Nsight Systems 文档](https://docs.nvidia.com/nsight-systems/)、[Nsight Compute 文档](https://docs.nvidia.com/nsight-compute/)（含 Kernel Profiling Guide）<br>- [PyTorch Profiler 官方教程](https://docs.pytorch.org/tutorials/recipes/recipes/profiler_recipe.html)                                                                                                                                                                                                                                                                                                |
| 编译与量化          | - [torch.compile 官方文档](https://docs.pytorch.org/docs/stable/torch.compiler.html)：编译栈与调优入口<br>- [llm-compressor](https://github.com/vllm-project/llm-compressor)：vLLM 生态量化工具；[llm-awq](https://github.com/mit-han-lab/llm-awq)：AWQ 量化官方实现                                                                                                                                                                                                                                                                                                                   |
| 分布式训练系统        | - [HF Ultra-Scale Playbook](https://huggingface.co/spaces/nanotron/ultrascale-playbook)（[中文版](https://huggingface.co/spaces/Gantrol/ultrascale-playbook-zh-cn)）与 [nanotron](https://github.com/huggingface/nanotron)：3D 并行训练最小实现<br>- [DeepSpeed 官网](https://www.deepspeed.ai/)、[Megatron-LM](https://github.com/NVIDIA/Megatron-LM)：TP/PP 并行的工业级参考实现<br>- [Stanford CS336](https://cs336.stanford.edu/)：Assignment 2（Systems）即 Kernel 剖析与优化实战                                                                                                             |                                                            |

# 技术优先级与学习深度

遵循「先主干后细节、先工程后底层」，不同技术匹配不同深度，避免平均用力。

| 阶段 | 核心技术                                | 学习深度               | 优先级 |
| -- | ----------------------------------- | ------------------ | --- |
| A  | Go、Docker、Kubernetes、CRD、Controller | 熟练，能独立开发           | 最高  |
| A  | PostgreSQL、Prometheus、Grafana       | 熟练，能搭建与排障          | 高   |
| B  | PyTorch（含 DDP）、MLflow               | 能独立集成到平台           | 高   |
| B  | Airflow / 工作流编排                     | 理解机制，实践一种          | 中   |
| C  | vLLM / SGLang                       | 至少深入一种，掌握机制与调优     | 最高  |
| C  | Serving、Routing、Monitoring          | 能独立搭建生产级平台         | 高   |
| D  | Device Plugin、GPU Operator、DCGM     | 熟练部署、运维与排障         | 高   |
| D  | Kueue / Volcano                     | 至少深入一种             | 高   |
| E  | CUDA、Triton                         | 能写基础 Kernel，理解优化逻辑 | 中   |
| E  | NCCL、RDMA                           | 理解原理，能定位通信瓶颈       | 中   |
| E  | Nsight、torch.compile、性能分析           | 能独立完成全链路剖析与优化      | 高   |

