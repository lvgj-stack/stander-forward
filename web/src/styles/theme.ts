import type { GlobalThemeOverrides } from 'naive-ui'

// 与 global.css 的「黑白奶牛」变量保持一致；naive-ui 需要具体色值，无法直接读 CSS 变量
const shared = {
  borderRadius: '10px',
  borderRadiusSmall: '8px',
  fontFamily: '"PingFang SC", "HarmonyOS Sans SC", "Microsoft YaHei", system-ui, -apple-system, sans-serif',
  fontFamilyMono: '"JetBrains Mono Variable", "SFMono-Regular", Menlo, Consolas, monospace',
}

interface Palette {
  surface: string
  head: string
  hover: string
  line: string
  /** 默认按钮的描边 */
  outline: string
  muted: string
  onPrimary: string
  sider: string
}

const components = (c: Palette): GlobalThemeOverrides => ({
  Card: { borderRadius: '16px', paddingMedium: '20px 22px', titleFontWeight: '700' },
  DataTable: { thColor: c.head, tdColor: c.surface, tdColorHover: c.hover, borderColor: c.line, thFontWeight: '600', thTextColor: c.muted },
  Button: {
    fontWeight: '600',
    border: `1.5px solid ${c.outline}`,
    borderHover: `1.5px solid ${c.outline}`,
    borderPressed: `1.5px solid ${c.outline}`,
    borderFocus: `1.5px solid ${c.outline}`,
    textColorPrimary: c.onPrimary,
    textColorHoverPrimary: c.onPrimary,
    textColorPressedPrimary: c.onPrimary,
    textColorFocusPrimary: c.onPrimary,
    textColorDisabledPrimary: c.onPrimary,
  },
  Layout: { siderColor: c.sider, headerColor: 'transparent', color: 'transparent' },
  Tag: { borderRadius: '6px' },
  Dialog: { borderRadius: '16px' },
  // 复选框只有 16px，跟着 borderRadiusSmall 会成正圆，看着像单选
  Checkbox: { borderRadius: '5px' },
})

export const lightOverrides: GlobalThemeOverrides = {
  common: {
    ...shared,
    primaryColor: '#1C1B20',
    primaryColorHover: '#3A3842',
    primaryColorPressed: '#000000',
    primaryColorSuppl: '#3A3842',
    infoColor: '#3F5BD8',
    infoColorHover: '#5872E6',
    infoColorPressed: '#3249B8',
    successColor: '#178A45',
    successColorHover: '#1FA055',
    successColorPressed: '#126F37',
    warningColor: '#C25A00',
    warningColorHover: '#D66A0C',
    warningColorPressed: '#9E4900',
    errorColor: '#D42E4A',
    errorColorHover: '#E24A63',
    errorColorPressed: '#AD2339',
    bodyColor: '#F6F4EE',
    cardColor: '#FFFFFF',
    modalColor: '#FFFFFF',
    popoverColor: '#FFFFFF',
    tableColor: '#FFFFFF',
    actionColor: '#F3F1EA',
    hoverColor: 'rgba(28, 27, 32, 0.06)',
    borderColor: '#DCD8CD',
    dividerColor: '#E6E2D8',
    textColorBase: '#1C1B20',
    textColor1: '#1C1B20',
    textColor2: '#35333B',
    textColor3: '#76726A',
  },
  ...components({
    surface: '#FFFFFF', head: '#F3F1EA', hover: '#FAF9F5', line: '#E6E2D8', outline: '#1C1B20',
    muted: '#55525B', onPrimary: '#FFFDF8', sider: '#1C1B20',
  }),
}

export const darkOverrides: GlobalThemeOverrides = {
  common: {
    ...shared,
    primaryColor: '#F3F1EA',
    primaryColorHover: '#FFFFFF',
    primaryColorPressed: '#D9D6CC',
    primaryColorSuppl: '#FFFFFF',
    infoColor: '#8FA8FF',
    infoColorHover: '#A9BCFF',
    infoColorPressed: '#7590F0',
    successColor: '#4ADE80',
    successColorHover: '#6EE79A',
    warningColor: '#FF9D4D',
    warningColorHover: '#FFB474',
    errorColor: '#FF6B84',
    errorColorHover: '#FF8A9E',
    bodyColor: '#111114',
    cardColor: '#19191E',
    modalColor: '#1C1C22',
    popoverColor: '#26262E',
    tableColor: '#19191E',
    inputColor: '#141418',
    actionColor: '#222229',
    hoverColor: 'rgba(243, 241, 234, 0.07)',
    borderColor: '#34333D',
    dividerColor: '#2A2A32',
    textColorBase: '#F3F1EA',
    textColor1: '#F3F1EA',
    textColor2: '#D6D3CB',
    textColor3: '#908D86',
  },
  ...components({
    surface: '#19191E', head: '#202027', hover: '#22222A', line: '#2C2C35', outline: '#4C4B57',
    muted: '#BAB7B0', onPrimary: '#1C1B20', sider: '#0A0A0C',
  }),
  // 主色是奶白，开关用猫眼黄表示「开」，墨色滑块才看得见
  Switch: { railColorActive: '#F6CC4D', railColor: 'rgba(243,241,234,0.36)', buttonColor: '#1C1B20' },
}

/** ECharts 要具体色值。上行 / 下行 / 连接数三色跑过 dataviz 的校验脚本（色觉差异与对比度） */
export const chartColors = (dark: boolean) =>
  dark
    ? {
        up: '#BD8B00', down: '#6B86EE', conn: '#1FA28A', other: 'rgba(243,241,234,0.28)',
        today: '#F6CC4D', past: 'rgba(243,241,234,0.4)', axis: '#908D86', grid: 'rgba(243,241,234,0.1)',
        hover: 'rgba(243,241,234,0.06)', tipBg: '#26262E', tipLine: '#42414C', tipText: '#F3F1EA',
      }
    : {
        up: '#D99A00', down: '#3F5BD8', conn: '#0B8F79', other: 'rgba(28,27,32,0.22)',
        today: '#D99A00', past: 'rgba(28,27,32,0.5)', axis: '#76726A', grid: 'rgba(28,27,32,0.08)',
        hover: 'rgba(28,27,32,0.04)', tipBg: '#FFFFFF', tipLine: '#1C1B20', tipText: '#1C1B20',
      }
