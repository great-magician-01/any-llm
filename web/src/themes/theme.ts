import type { GlobalThemeOverrides } from 'naive-ui'
import { colorFamily, rgba, themeById, type ThemeId } from '@/utils/themes'

/**
 * 全局 naive-ui 主题覆盖（单一皮肤）：由 App.vue 按 useTheme() 的 theme 取得。
 *
 * 颜色全部来自主题注册表（utils/themes.ts）——基础色 → 色族 / 表面 / 文字，
 * 这里只负责把注册表的值摊到 naive 的 common 与各组件上，不再自带第二套色值。
 * 密度与圆角是新视觉语言的固定尺度（13px 正文、8px 控件圆角、12px 面板圆角、32px 控件高度）。
 */

type Common = NonNullable<GlobalThemeOverrides['common']>

function buildCommon(theme: ThemeId): Common {
  const c = themeById(theme).css
  const primary = colorFamily(c.accent)
  const success = colorFamily(c.ok)
  const warning = colorFamily(c.warn)
  const error = colorFamily(c.err)
  const info = colorFamily(c.info)
  return {
    primaryColor: primary.color,
    primaryColorHover: primary.hover,
    primaryColorPressed: primary.pressed,
    primaryColorSuppl: primary.suppl,
    successColor: success.color,
    successColorHover: success.hover,
    successColorPressed: success.pressed,
    successColorSuppl: success.suppl,
    warningColor: warning.color,
    warningColorHover: warning.hover,
    warningColorPressed: warning.pressed,
    warningColorSuppl: warning.suppl,
    errorColor: error.color,
    errorColorHover: error.hover,
    errorColorPressed: error.pressed,
    errorColorSuppl: error.suppl,
    infoColor: info.color,
    infoColorHover: info.hover,
    infoColorPressed: info.pressed,
    infoColorSuppl: info.suppl,

    borderRadius: '8px',
    borderRadiusSmall: '6px',
    fontSize: '13px',
    fontSizeSmall: '12px',
    fontFamily:
      "Inter, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif",
    fontFamilyMono: "'JetBrains Mono', 'Cascadia Code', 'Cascadia Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",

    bodyColor: c.bg,
    cardColor: c.elevated,
    modalColor: c.elevated,
    popoverColor: c.elevated,
    inputColor: c.subtle,
    actionColor: c.subtle,
    hoverColor: c.subtle,

    textColorBase: c.text2,
    textColor1: c.text1,
    textColor2: c.text2,
    textColor3: c.text3,
    placeholderColor: c.text4,
    borderColor: c.border,
    dividerColor: c.border,
  }
}

export function themeOverrides(theme: ThemeId = 'dark'): GlobalThemeOverrides {
  const t = themeById(theme)
  const c = t.css
  const ring = '0 0 0 3px ' + rgba(t.rgb, 0.24)
  return {
    common: buildCommon(theme),
    Layout: {
      color: c.bg,
      siderColor: c.bg,
    },
    Card: {
      color: c.elevated,
      borderColor: c.border,
      borderRadius: '12px',
      titleFontWeight: '600',
      titleFontSizeMedium: '14px',
      titleFontSizeSmall: '13px',
      paddingMedium: '14px 18px',
      paddingSmall: '10px 14px',
    },
    DataTable: {
      borderColor: c.border,
      thColor: 'transparent',
      thColorHover: c.subtle,
      tdColor: 'transparent',
      tdColorHover: c.subtle,
      thTextColor: c.text3,
      tdTextColor: c.text2,
      thFontWeight: '500',
      fontSizeMedium: '13px',
      fontSizeSmall: '12px',
    },
    Button: {
      borderRadiusMedium: '8px',
      borderRadiusSmall: '7px',
      heightMedium: '32px',
      heightSmall: '28px',
      paddingMedium: '0 12px',
      paddingSmall: '0 10px',
      fontSizeMedium: '13px',
      fontSizeSmall: '12px',
      fontWeight: '500',
      textColor: c.text2,
      textColorHover: c.text1,
      border: '1px solid ' + c.borderStrong,
      borderHover: '1px solid ' + c.text4,
    },
    Input: {
      borderRadius: '8px',
      heightMedium: '32px',
      heightSmall: '28px',
      fontSizeMedium: '13px',
      color: c.subtle,
      colorFocus: c.subtle,
      border: '1px solid ' + c.border,
      borderHover: '1px solid ' + c.borderStrong,
      borderFocus: '1px solid ' + c.accent,
      boxShadowFocus: ring,
      placeholderColor: c.text4,
      textColor: c.text1,
      caretColor: c.accent,
    },
    Select: {
      peers: {
        InternalSelection: {
          borderRadius: '8px',
          heightMedium: '32px',
          heightSmall: '28px',
          fontSizeMedium: '13px',
          color: c.subtle,
          colorActive: c.subtle,
          border: '1px solid ' + c.border,
          borderHover: '1px solid ' + c.borderStrong,
          borderActive: '1px solid ' + c.accent,
          borderFocus: '1px solid ' + c.accent,
          boxShadowActive: ring,
          boxShadowFocus: ring,
          textColor: c.text1,
          placeholderColor: c.text4,
          caretColor: c.accent,
        },
      },
    },
    Modal: {
      borderRadius: '14px',
      color: c.elevated,
    },
    Tag: {
      borderRadius: '6px',
      heightSmall: '21px',
      fontSizeSmall: '11px',
      color: 'transparent',
      textColor: c.text2,
      border: '1px solid ' + c.borderStrong,
    },
    Progress: {
      railColor: c.subtle,
      railHeight: '4px',
      fillColor: c.accent,
      fillColorInfo: c.info,
      fillColorSuccess: c.ok,
      fillColorWarning: c.warn,
      fillColorError: c.err,
      fontSize: '11px',
    },
    Radio: {
      buttonBorderRadius: '7px',
      buttonColor: 'transparent',
      buttonColorActive: c.elevated,
      buttonTextColor: c.text3,
      buttonTextColorActive: c.accentText,
      buttonTextColorHover: c.text1,
      buttonBorderColor: c.border,
      buttonBorderColorActive: rgba(t.rgb, 0.36),
      buttonBorderColorHover: c.borderStrong,
    },
    Switch: {
      railColor: c.borderStrong,
      railColorActive: c.accent,
      buttonColor: '#ffffff',
    },
    Form: {
      labelTextColor: c.text2,
      labelFontSizeTopMedium: '12px',
    },
    Alert: {
      borderRadius: '8px',
    },
  }
}
