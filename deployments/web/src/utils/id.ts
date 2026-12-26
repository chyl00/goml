// 幂等键生成：后端创建接口（任务/训练/推理/工作空间/仓库/模型版本/实验数据/导出）要求客户端生成 id（幂等键）。
// 优先 crypto.randomUUID，降级到时间戳+随机串（非安全上下文/旧浏览器）。
export function genId(prefix = 'id'): string {
  const uuid =
    typeof crypto !== 'undefined' && 'randomUUID' in crypto
      ? crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
  return `${prefix}-${uuid}`
}
