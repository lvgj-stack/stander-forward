<script setup lang="ts">
import { computed, type Component } from 'vue'
import { NButton, NDropdown, NIcon, useDialog, type DropdownOption } from 'naive-ui'
import { Dots } from '@vicons/tabler'
import { renderIcon } from '@/components/AppIcon'

/** 表格行的次要操作（spec 0031）：收进「⋯」菜单；带 confirm 的操作先弹确认框 */
export interface RowAction {
  label: string
  icon: Component
  run: () => unknown
  /** 确认框正文；有它就先确认再执行 */
  confirm?: string
  danger?: boolean
  disabled?: boolean
}
const props = defineProps<{ actions: RowAction[]; name: string; loading?: boolean }>()
const dialog = useDialog()

const options = computed<DropdownOption[]>(() =>
  props.actions.map((a) => ({
    key: a.label,
    label: a.label,
    icon: renderIcon(a.icon),
    disabled: a.disabled,
    props: a.danger ? { class: 'row-menu-danger' } : undefined,
  })),
)

function select(key: string) {
  // 点选的这一刻就取出动作：之后表格刷新，也不会让确认框换成别的行
  const action = props.actions.find((a) => a.label === key)
  if (!action) return
  if (!action.confirm) {
    action.run()
    return
  }
  const open = action.danger ? dialog.error : dialog.warning
  open({
    title: `${action.label}确认`,
    content: action.confirm,
    positiveText: action.label,
    negativeText: '取消',
    style: { maxWidth: '94vw', overflowWrap: 'anywhere' },
    onPositiveClick: () => {
      action.run()
    },
  })
}
</script>

<template>
  <NDropdown trigger="click" placement="bottom-end" :options="options" :disabled="loading" @select="select">
    <NButton size="small" quaternary :loading="loading" :aria-label="`${name} 的更多操作`" aria-haspopup="menu">
      <template #icon><NIcon :component="Dots" /></template>
    </NButton>
  </NDropdown>
</template>
