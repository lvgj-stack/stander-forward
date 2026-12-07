import type { GlobalThemeOverrides } from 'naive-ui'

const common = {
  primaryColor: '#6366F1',
  primaryColorHover: '#818CF8',
  primaryColorPressed: '#4F46E5',
  primaryColorSuppl: '#818CF8',
  infoColor: '#0EA5E9',
  infoColorHover: '#38BDF8',
  successColor: '#10B981',
  successColorHover: '#34D399',
  warningColor: '#F59E0B',
  warningColorHover: '#FBBF24',
  errorColor: '#EF4444',
  errorColorHover: '#F87171',
  borderRadius: '10px',
  borderRadiusSmall: '8px',
  fontFamily:
    '"Inter", "PingFang SC", "HarmonyOS Sans SC", "Microsoft YaHei", system-ui, -apple-system, sans-serif',
  fontFamilyMono: '"JetBrains Mono", "SFMono-Regular", Menlo, Consolas, monospace',
}

export const lightOverrides: GlobalThemeOverrides = {
  common: { ...common, bodyColor: '#F5F6FA', cardColor: '#FFFFFF', modalColor: '#FFFFFF', popoverColor: '#FFFFFF', tableColor: '#FFFFFF', borderColor: '#E7E8EE', dividerColor: '#EEF0F4' },
  Card: { borderRadius: '16px', paddingMedium: '20px 22px' },
  DataTable: { thColor: '#F8F9FC', tdColorHover: '#F8F9FF', borderColor: '#EEF0F4', thFontWeight: '600' },
  Button: { fontWeight: '500' },
  Layout: { siderColor: '#FFFFFF', headerColor: 'rgba(255,255,255,0.75)', color: '#F5F6FA' },
  Menu: { itemHeight: '42px', borderRadius: '10px' },
  Tag: { borderRadius: '6px' },
}

export const darkOverrides: GlobalThemeOverrides = {
  common: { ...common, primaryColor: '#818CF8', primaryColorHover: '#A5B4FC', primaryColorPressed: '#6366F1', primaryColorSuppl: '#6366F1', bodyColor: '#0B0D14', cardColor: '#12151F', modalColor: '#151926', popoverColor: '#181C2A', tableColor: '#12151F', borderColor: '#232838', dividerColor: '#1E2230', inputColor: '#0F121B' },
  Card: { borderRadius: '16px', paddingMedium: '20px 22px' },
  DataTable: { thColor: '#151926', tdColor: '#12151F', tdColorHover: '#171B29', borderColor: '#1E2230', thFontWeight: '600' },
  Button: { fontWeight: '500' },
  Layout: { siderColor: '#0E1019', headerColor: 'rgba(11,13,20,0.7)', color: '#0B0D14' },
  Menu: { itemHeight: '42px', borderRadius: '10px' },
  Tag: { borderRadius: '6px' },
}
