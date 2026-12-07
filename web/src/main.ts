import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import { setUnauthorizedHandler } from './api/http'
import '@fontsource-variable/unbounded'
import '@fontsource-variable/jetbrains-mono'
import './styles/global.css'

const app = createApp(App)
app.use(createPinia())
app.use(router)
setUnauthorizedHandler(() => {
  if (router.currentRoute.value.name !== 'login') {
    router.replace({ name: 'login', query: { redirect: router.currentRoute.value.fullPath } })
  }
})
app.mount('#app')
