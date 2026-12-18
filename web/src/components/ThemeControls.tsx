import { MonitorIcon, MoonIcon, SunIcon } from './Icons';
import {
  useTheme,
  type FontFamily,
  type FontSize,
  type ThemeAccent,
  type ThemeMode
} from '../theme/ThemeProvider';
import { useI18n } from '../i18n/I18nProvider';
import type { MessageKey } from '../i18n/messages';

const modeOptions: Array<{
  value: ThemeMode;
  labelKey: MessageKey;
  shortKey: MessageKey;
  icon: typeof MonitorIcon;
}> = [
  {
    value: 'system',
    labelKey: 'theme.mode.system',
    shortKey: 'theme.mode.systemShort',
    icon: MonitorIcon
  },
  {
    value: 'light',
    labelKey: 'theme.mode.light',
    shortKey: 'theme.mode.lightShort',
    icon: SunIcon
  },
  { value: 'dark', labelKey: 'theme.mode.dark', shortKey: 'theme.mode.darkShort', icon: MoonIcon }
];

const accentOptions: Array<{ value: ThemeAccent; labelKey: MessageKey; className: string }> = [
  { value: 'ember', labelKey: 'theme.accent.ember', className: 'swatch-ember' },
  { value: 'amber', labelKey: 'theme.accent.amber', className: 'swatch-amber' },
  { value: 'teal', labelKey: 'theme.accent.teal', className: 'swatch-teal' },
  { value: 'indigo', labelKey: 'theme.accent.indigo', className: 'swatch-indigo' }
];

const fontSizeOptions: Array<{ value: FontSize; labelKey: MessageKey; sampleClass: string }> = [
  { value: 'small', labelKey: 'theme.fontSize.small', sampleClass: 'type-sample-sm' },
  { value: 'medium', labelKey: 'theme.fontSize.medium', sampleClass: 'type-sample-md' },
  { value: 'large', labelKey: 'theme.fontSize.large', sampleClass: 'type-sample-lg' }
];

const fontFamilyOptions: Array<{ value: FontFamily; labelKey: MessageKey; sampleClass: string }> = [
  { value: 'sans', labelKey: 'theme.fontFamily.sans', sampleClass: 'type-sample-sans' },
  { value: 'serif', labelKey: 'theme.fontFamily.serif', sampleClass: 'type-sample-serif' }
];

export function ThemeModeSwitch({ compact = false }: { compact?: boolean }) {
  const { mode, setMode } = useTheme();
  const { t } = useI18n();
  return (
    <div
      className={`mode-switch${compact ? ' is-compact' : ''}`}
      role="group"
      aria-label={t('theme.modeGroupAria')}
    >
      {modeOptions.map((option) => {
        const Icon = option.icon;
        return (
          <button
            key={option.value}
            type="button"
            className="mode-option"
            aria-pressed={mode === option.value}
            onClick={() => setMode(option.value)}
            title={t(option.labelKey)}
          >
            <Icon size={compact ? 15 : 17} />
            <span>{t(compact ? option.shortKey : option.labelKey)}</span>
          </button>
        );
      })}
    </div>
  );
}

export function AccentPicker({ compact = false }: { compact?: boolean }) {
  const { accent, setAccent } = useTheme();
  const { t } = useI18n();
  return (
    <div
      className={`accent-picker${compact ? ' is-compact' : ''}`}
      role="radiogroup"
      aria-label={t('theme.accentGroupAria')}
    >
      {accentOptions.map((option) => (
        <button
          key={option.value}
          type="button"
          role="radio"
          aria-checked={accent === option.value}
          className="accent-option"
          onClick={() => setAccent(option.value)}
          title={t(option.labelKey)}
        >
          <span className={`accent-dot ${option.className}`} />
          {!compact && <span>{t(option.labelKey)}</span>}
          <span className="sr-only">{t(option.labelKey)}</span>
        </button>
      ))}
    </div>
  );
}

export function FontSizePicker() {
  const { fontSize, setFontSize } = useTheme();
  const { t } = useI18n();
  return (
    <div className="type-switch" role="group" aria-label={t('theme.fontSizeGroupAria')}>
      {fontSizeOptions.map((option) => (
        <button
          key={option.value}
          type="button"
          className="type-option"
          aria-pressed={fontSize === option.value}
          onClick={() => setFontSize(option.value)}
          title={t(option.labelKey)}
        >
          <span className={`type-sample ${option.sampleClass}`}>Aa</span>
          <span>{t(option.labelKey)}</span>
        </button>
      ))}
    </div>
  );
}

export function FontFamilyPicker() {
  const { fontFamily, setFontFamily } = useTheme();
  const { t } = useI18n();
  return (
    <div className="type-switch" role="group" aria-label={t('theme.fontFamilyGroupAria')}>
      {fontFamilyOptions.map((option) => (
        <button
          key={option.value}
          type="button"
          className="type-option"
          aria-pressed={fontFamily === option.value}
          onClick={() => setFontFamily(option.value)}
          title={t(option.labelKey)}
        >
          <span className={`type-sample ${option.sampleClass}`}>Ag</span>
          <span>{t(option.labelKey)}</span>
        </button>
      ))}
    </div>
  );
}

export function ThemeQuickToggle() {
  const { mode, setMode } = useTheme();
  const { t } = useI18n();
  const current = modeOptions.find((option) => option.value === mode) ?? modeOptions[0];
  const nextMode: ThemeMode = mode === 'system' ? 'light' : mode === 'light' ? 'dark' : 'system';
  const next = modeOptions.find((option) => option.value === nextMode) ?? modeOptions[0];
  const Icon = current.icon;
  return (
    <button
      type="button"
      className="icon-button theme-quick"
      onClick={() => setMode(nextMode)}
      aria-label={t('theme.quickAria', { current: t(current.labelKey), next: t(next.labelKey) })}
      title={t('theme.quickTitle', { current: t(current.labelKey), next: t(next.labelKey) })}
    >
      <Icon size={18} />
    </button>
  );
}

export function AppearancePanel({
  compact = false,
  showHeading = true
}: {
  compact?: boolean;
  showHeading?: boolean;
}) {
  const { mode, resolved } = useTheme();
  const { t } = useI18n();
  const current = modeOptions.find((option) => option.value === mode) ?? modeOptions[0];
  return (
    <section
      className={`appearance-panel${compact ? ' is-compact' : ''}`}
      aria-label={t('theme.appearance')}
    >
      {!compact && showHeading && (
        <div className="appearance-head">
          <span className="mono eyebrow">{t('theme.appearance')}</span>
          <span className="appearance-current">
            {t(current.labelKey)}
            {mode === 'system'
              ? ` · ${resolved === 'dark' ? t('theme.resolved.dark') : t('theme.resolved.light')}`
              : ''}
          </span>
        </div>
      )}
      <ThemeModeSwitch compact={compact} />
      <div className="appearance-types">
        <div className="appearance-type-row">
          <span className="mono appearance-type-label">{t('theme.fontSize')}</span>
          <FontSizePicker />
        </div>
        <div className="appearance-type-row">
          <span className="mono appearance-type-label">{t('theme.fontFamily')}</span>
          <FontFamilyPicker />
        </div>
      </div>
      <AccentPicker compact={compact} />
    </section>
  );
}
