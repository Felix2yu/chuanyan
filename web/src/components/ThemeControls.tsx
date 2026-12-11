import {
  MonitorIcon,
  MoonIcon,
  SunIcon,
} from "./Icons";
import {
  useTheme,
  type ThemeAccent,
  type ThemeMode,
} from "../theme/ThemeProvider";

const modeOptions: Array<{
  value: ThemeMode;
  label: string;
  short: string;
  icon: typeof MonitorIcon;
}> = [
  { value: "system", label: "跟随系统", short: "系统", icon: MonitorIcon },
  { value: "light", label: "浅色", short: "浅色", icon: SunIcon },
  { value: "dark", label: "深色", short: "深色", icon: MoonIcon },
];

const accentOptions: Array<{ value: ThemeAccent; label: string; className: string }> = [
  { value: "ember", label: "朱砂", className: "swatch-ember" },
  { value: "amber", label: "琥珀", className: "swatch-amber" },
  { value: "teal", label: "青瓷", className: "swatch-teal" },
  { value: "indigo", label: "靛蓝", className: "swatch-indigo" },
];

export function ThemeModeSwitch({ compact = false }: { compact?: boolean }) {
  const { mode, setMode } = useTheme();
  return (
    <div className={`mode-switch${compact ? " is-compact" : ""}`} role="group" aria-label="外观模式">
      {modeOptions.map((option) => {
        const Icon = option.icon;
        return (
          <button
            key={option.value}
            type="button"
            className="mode-option"
            aria-pressed={mode === option.value}
            onClick={() => setMode(option.value)}
            title={option.label}
          >
            <Icon size={compact ? 15 : 17} />
            <span>{compact ? option.short : option.label}</span>
          </button>
        );
      })}
    </div>
  );
}

export function AccentPicker({ compact = false }: { compact?: boolean }) {
  const { accent, setAccent } = useTheme();
  return (
    <div className={`accent-picker${compact ? " is-compact" : ""}`} role="radiogroup" aria-label="强调色">
      {accentOptions.map((option) => (
        <button
          key={option.value}
          type="button"
          role="radio"
          aria-checked={accent === option.value}
          className="accent-option"
          onClick={() => setAccent(option.value)}
          title={option.label}
        >
          <span className={`accent-dot ${option.className}`} />
          {!compact && <span>{option.label}</span>}
          <span className="sr-only">{option.label}</span>
        </button>
      ))}
    </div>
  );
}

export function ThemeQuickToggle() {
  const { mode, setMode } = useTheme();
  const current = modeOptions.find((option) => option.value === mode) ?? modeOptions[0];
  const nextMode: ThemeMode = mode === "system" ? "light" : mode === "light" ? "dark" : "system";
  const next = modeOptions.find((option) => option.value === nextMode) ?? modeOptions[0];
  const Icon = current.icon;
  return (
    <button
      type="button"
      className="icon-button theme-quick"
      onClick={() => setMode(nextMode)}
      aria-label={`外观模式：${current.label}，切换到${next.label}`}
      title={`外观：${current.label} · 点击切换到${next.label}`}
    >
      <Icon size={18} />
    </button>
  );
}

export function AppearancePanel({
  compact = false,
  showHeading = true,
}: {
  compact?: boolean;
  showHeading?: boolean;
}) {
  const { mode, resolved } = useTheme();
  const current = modeOptions.find((option) => option.value === mode) ?? modeOptions[0];
  return (
    <section className={`appearance-panel${compact ? " is-compact" : ""}`} aria-label="外观设置">
      {!compact && showHeading && (
        <div className="appearance-head">
          <span className="mono eyebrow">APPEARANCE</span>
          <span className="appearance-current">
            {current.label}
            {mode === "system" ? ` · ${resolved === "dark" ? "深色" : "浅色"}` : ""}
          </span>
        </div>
      )}
      <ThemeModeSwitch compact={compact} />
      <AccentPicker compact={compact} />
    </section>
  );
}
