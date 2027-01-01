// 主题控件的选项数据（原 ThemeControls.tsx 顶部的常量，框架无关）。
import type { FontFamily, FontSize, ThemeAccent, ThemeMode } from './theme.svelte';
import type { MessageKey } from '../i18n/messages';
import type { IconName } from './icons';

export const modeOptions: Array<{
  value: ThemeMode;
  labelKey: MessageKey;
  shortKey: MessageKey;
  icon: IconName;
}> = [
  {
    value: 'system',
    labelKey: 'theme.mode.system',
    shortKey: 'theme.mode.systemShort',
    icon: 'Monitor'
  },
  { value: 'light', labelKey: 'theme.mode.light', shortKey: 'theme.mode.lightShort', icon: 'Sun' },
  { value: 'dark', labelKey: 'theme.mode.dark', shortKey: 'theme.mode.darkShort', icon: 'Moon' }
];

export const accentOptions: Array<{ value: ThemeAccent; labelKey: MessageKey; className: string }> =
  [
    { value: 'ember', labelKey: 'theme.accent.ember', className: 'swatch-ember' },
    { value: 'amber', labelKey: 'theme.accent.amber', className: 'swatch-amber' },
    { value: 'teal', labelKey: 'theme.accent.teal', className: 'swatch-teal' },
    { value: 'indigo', labelKey: 'theme.accent.indigo', className: 'swatch-indigo' }
  ];

export const fontSizeOptions: Array<{
  value: FontSize;
  labelKey: MessageKey;
  sampleClass: string;
}> = [
  { value: 'small', labelKey: 'theme.fontSize.small', sampleClass: 'type-sample-sm' },
  { value: 'medium', labelKey: 'theme.fontSize.medium', sampleClass: 'type-sample-md' },
  { value: 'large', labelKey: 'theme.fontSize.large', sampleClass: 'type-sample-lg' }
];

export const fontFamilyOptions: Array<{
  value: FontFamily;
  labelKey: MessageKey;
  sampleClass: string;
}> = [
  { value: 'sans', labelKey: 'theme.fontFamily.sans', sampleClass: 'type-sample-sans' },
  { value: 'serif', labelKey: 'theme.fontFamily.serif', sampleClass: 'type-sample-serif' }
];
