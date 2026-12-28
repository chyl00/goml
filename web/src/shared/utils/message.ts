// 轻量消息提示代理：按需动态加载 ant-design-vue 的 message 运行时。
// 多数页面首屏不需要 toast，静态引入 message 会把 Modal/Notification 等共享运行时打进首屏 chunk。
// 用法与 ant-design-vue 的 message 保持一致：message.success/error/info/warning。

type MessageArgs = [content: unknown, duration?: number, onClose?: () => void]
interface MessageApi {
  success: (...args: MessageArgs) => unknown
  error: (...args: MessageArgs) => unknown
  info: (...args: MessageArgs) => unknown
  warning: (...args: MessageArgs) => unknown
  loading: (...args: MessageArgs) => unknown
}

let apiPromise: Promise<MessageApi> | null = null

function loadMessage(): Promise<MessageApi> {
  if (!apiPromise) {
    apiPromise = import('ant-design-vue/es/message').then((m) => m.default as unknown as MessageApi)
  }
  return apiPromise
}

function call(method: keyof MessageApi, args: MessageArgs) {
  void loadMessage().then((api) => {
    const fn = api[method]
    if (typeof fn === 'function') fn.apply(api, args)
  })
}

const message: MessageApi = {
  success: (...args) => call('success', args),
  error: (...args) => call('error', args),
  info: (...args) => call('info', args),
  warning: (...args) => call('warning', args),
  loading: (...args) => call('loading', args),
}

export default message