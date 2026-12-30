// 审计日志展示映射：把后端 action / resource 原始值转成可读中文，原始值保留给审计详情与 tooltip。

const ACTION_LABELS: Record<string, string> = {
  read: '查看数据',
  create_inference_api_key: '创建推理 API Key',
  revoke_inference_api_key: '吊销推理 API Key',
  rotate_inference_api_key: '轮转推理 API Key',
  create_inference_evaluation: '创建模型评测',
  release_inference_service: '发布推理服务',
  rollback_inference_service: '回滚推理服务',
  deploy_model_version: '部署模型版本',
  canary_auto_rollback: '灰度自动回滚',
  create_task: '提交批量任务',
  cancel_task: '取消批量任务',
  create_training: '创建训练作业',
  cancel_training: '取消训练作业',
  create_dataset: '注册数据集',
  create_export: '创建导出任务',
  create_project: '创建项目',
  delete_project: '删除项目',
}

const RESOURCE_LABELS: Record<string, string> = {
  audit_log: '审计日志',
  inference_api_key: '推理 API Key',
  api_key: 'API Key',
  inference_evaluation: '模型评测',
  inference_service: '推理服务',
  llm_model: '模型路由',
  model_version: '模型版本',
  experiment_data: '实验数据',
  dataset: '数据集',
  export: '导出任务',
  export_job: '导出任务',
  project: '项目',
  task: '批量任务',
  training: '训练作业',
  pipeline: '流水线',
  workspace: '工作空间',
  repo: '代码仓库',
  user: '用户',
  role: '角色',
}

const ROUTE_RESOURCE_LABELS: Array<[RegExp, string]> = [
  [/^\/api\/v1\/audit/, '审计日志'],
  [/^\/api\/v1\/tasks/, '批量任务'],
  [/^\/api\/v1\/training-jobs/, '训练作业'],
  [/^\/api\/v1\/training(?:\/|$)/, '训练作业'],
  // 推理子资源必须排在通用 /inference 之前，避免被误归类为“推理服务”
  [/^\/api\/v1\/inference\/api-keys/, 'API Key'],
  [/^\/api\/v1\/inference\/evaluations/, '模型评测'],
  [/^\/api\/v1\/inference\/usage/, '网关用量'],
  [/^\/api\/v1\/inference/, '推理服务'],
  [/^\/api\/v1\/webhook-templates/, 'Webhook'],
  [/^\/api\/v1\/model/, '模型资产'],
  [/^\/api\/v1\/experiment-data/, '实验数据'],
  [/^\/api\/v1\/experiments/, '实验数据'],
  [/^\/api\/v1\/datasets/, '数据集'],
  [/^\/api\/v1\/exports/, '导出中心'],
  [/^\/api\/v1\/projects/, '项目管理'],
  [/^\/api\/v1\/workspaces/, '工作空间'],
  [/^\/api\/v1\/repos/, '代码仓库'],
  [/^\/api\/v1\/users/, '用户管理'],
  [/^\/api\/v1\/roles/, '角色权限'],
  [/^\/api\/v1\/permissions/, '角色权限'],
  [/^\/api\/v1\/quickstart/, '快速上手'],
  [/^\/api\/v1\/form-options/, '表单候选'],
  [/^\/api\/v1\/dashboards/, '仪表盘'],
  [/^\/api\/v1\/favorites/, '收藏'],
  [/^\/api\/v1\/stats/, '平台概览'],
  [/^\/api\/v1\/health/, '健康检查'],
  [/^\/api\/v1\/templates/, '任务模板'],
  [/^\/api\/v1\/cron/, '定时任务'],
  [/^\/api\/v1\/clusters/, '集群管理'],
  [/^\/api\/v1\/cluster\/nodes/, '节点与算力'],
  [/^\/api\/v1\/ai/, 'AI 辅助'],
  [/^\/api\/v1\/auth/, '认证'],
]

function prettyRaw(raw: string): string {
  return raw.replace(/[-_:.]+/g, ' ').trim()
}

export function auditActionLabel(action?: string | null): string {
  if (!action) return '系统操作'
  return ACTION_LABELS[action] ?? prettyRaw(action)
}

export function auditResourceLabel(resource?: string | null): string {
  if (!resource) return '平台资源'
  const mapped = RESOURCE_LABELS[resource]
  if (mapped) return mapped
  if (resource.startsWith('/api/v1/')) {
    const hit = ROUTE_RESOURCE_LABELS.find(([pattern]) => pattern.test(resource))
    if (hit) return hit[1]
    const tail = resource.slice('/api/v1/'.length).split('/')[0]
    return tail ? prettyRaw(tail) : '平台接口'
  }
  return prettyRaw(resource)
}

export type AuditTone = 'neutral' | 'info' | 'success' | 'warning' | 'danger'

/** 通知项视觉色调：危险/写操作/读操作分组。 */
export function auditTone(action?: string | null): AuditTone {
  if (!action) return 'neutral'
  if (/(revoke|delete|cancel|rollback|failed)/i.test(action)) return 'danger'
  if (/(rotate|release|deploy|create|update|edit)/i.test(action)) return 'info'
  if (/read/i.test(action)) return 'neutral'
  if (/succeed|complete/i.test(action)) return 'success'
  return 'neutral'
}