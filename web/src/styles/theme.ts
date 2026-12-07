import type { GlobalThemeOverrides } from 'naive-ui'

// 与 global.css 的「夜间线路图」变量保持一致；naive-ui 需要具体色值，无法直接读 CSS 变量
const shared = {
  borderRadius: '8px',
  borderRadiusSmall: '6px',
  fontFamily: '"PingFang SC", "HarmonyOS Sans SC", "Microsoft YaHei", system-ui, -apple-system, sans-serif',
  fontFamilyMono: '"JetBrains Mono Variable", "SFMono-Regular", Menlo, Consolas, monospace',
}

const components = (c: { surface: string; head: string; hover: string; line: string; ink: string; onPrimary: string }): GlobalThemeOverrides => ({
  Card: { borderRadius: '14px', paddingMedium: '20px 22px', titleFontWeight: '700' },
  DataTable: { thColor: c.head, tdColor: c.surface, tdColorHover: c.hover, borderColor: c.line, thFontWeight: '600', thTextColor: c.ink },
  Button: {
    fontWeight: '600',
    textColorPrimary: c.onPrimary,
    textColorHoverPrimary: c.onPrimary,
    textColorPressedPrimary: c.onPrimary,
    textColorFocusPrimary: c.onPrimary,
  },
  Layout: { siderColor: c.surface, headerColor: 'transparent', color: 'transparent' },
  Tag: { borderRadius: '5px' },
  Dialog: { borderRadius: '14px' },
})

export const lightOverrides: GlobalThemeOverrides = {
  common: {
    ...shared,
    primaryColor: '#A35F00',
    primaryColorHover: '#B86E05',
    primaryColorPressed: '#8A4F00',
    primaryColorSuppl: '#B86E05',
    infoColor: '#3F5BD8',
    infoColorHover: '#5872E6',
    infoColorPressed: '#3249B8',
    successColor: '#17A34A',
    successColorHover: '#22B358',
    warningColor: '#D9660B',
    warningColorHover: '#EA7A1E',
    errorColor: '#E0344F',
    errorColorHover: '#EC4E67',
    bodyColor: '#EBEFF6',
    cardColor: '#FFFFFF',
    modalColor: '#FFFFFF',
    popoverColor: '#FFFFFF',
    tableColor: '#FFFFFF',
    borderColor: '#D9E0EC',
    dividerColor: '#E3E8F1',
    textColorBase: '#0C1630',
    textColor1: '#0C1630',
    textColor2: '#2C3858',
    textColor3: '#7D89A6',
  },
  ...components({ surface: '#FFFFFF', head: '#F3F5FA', hover: '#F6F8FC', line: '#E3E8F1', ink: '#7D89A6', onPrimary: '#FFFFFF' }),
}

export const darkOverrides: GlobalThemeOverrides = {
  common: {
    ...shared,
    primaryColor: '#FFB43C',
    primaryColorHover: '#FFC56A',
    primaryColorPressed: '#E89A12',
    primaryColorSuppl: '#FFC56A',
    infoColor: '#8FA8FF',
    infoColorHover: '#A9BCFF',
    infoColorPressed: '#7590F0',
    successColor: '#4ADE80',
    successColorHover: '#6EE79A',
    warningColor: '#FF8A3D',
    warningColorHover: '#FFA265',
    errorColor: '#FF5C7A',
    errorColorHover: '#FF7D95',
    bodyColor: '#08101F',
    cardColor: '#0D172C',
    modalColor: '#0F1B33',
    popoverColor: '#13213C',
    tableColor: '#0D172C',
    inputColor: '#0A1427',
    actionColor: '#122039',
    hoverColor: 'rgba(143, 168, 255, 0.08)',
    borderColor: '#1C2A47',
    dividerColor: '#18243F',
    textColorBase: '#E9EEFA',
    textColor1: '#E9EEFA',
    textColor2: '#C3CCE2',
    textColor3: '#93A1C2',
  },
  ...components({ surface: '#0D172C', head: '#0F1B33', hover: '#111F3A', line: '#18243F', ink: '#93A1C2', onPrimary: '#1A1203' }),
}
