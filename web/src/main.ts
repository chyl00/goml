import { createApp } from 'vue'
import { createPinia } from 'pinia'
import 'ant-design-vue/dist/reset.css'
import App from './App.vue'
import { router } from './router'
import { setupA11yPatches } from './shared/utils/a11y'
import './styles/global.css'

// Ant Design Vue 组件由 unplugin-vue-components + AntDesignVueResolver 按路由按需引入，
// 主入口不再全量 app.use(Antd)，避免首屏加载完整组件库。
createApp(App).use(createPinia()).use(router).mount('#app')
setupA11yPatches()