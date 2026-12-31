import { h, type Component } from 'vue'
import { NIcon } from 'naive-ui'
import {
  Dashboard, ChartBar, Route, Server, World, Link, Stack2, Users, Settings, FileCode,
} from '@vicons/tabler'

const map: Record<string, Component> = {
  'file-code': FileCode,
  dashboard: Dashboard, chart: ChartBar, route: Route, server: Server, world: World, link: Link, stack: Stack2, users: Users, settings: Settings,
}

export const iconOf = (name: string): Component | undefined => map[name]

export function renderIcon(icon: Component | string, size?: number) {
  const comp = typeof icon === 'string' ? map[icon] : icon
  return () => h(NIcon, { size }, { default: () => (comp ? h(comp) : null) })
}
