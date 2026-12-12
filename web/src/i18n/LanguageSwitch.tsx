import { useI18n } from "./I18nProvider";
import type { Lang } from "./messages";

const options: Array<{ value: Lang; label: string }> = [
  { value: "zh", label: "中文" },
  { value: "en", label: "EN" },
];

/** 语言选择：界面只显示一种语言，切换后立即生效。 */
export function LanguageSwitch({ compact = false }: { compact?: boolean }) {
  const { lang, setLang, t } = useI18n();
  return (
    <div
      className={`language-switch${compact ? " is-compact" : ""}`}
      role="group"
      aria-label={t("language.aria")}
    >
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          className="language-option"
          aria-pressed={lang === option.value}
          title={option.value === "zh" ? t("language.zh") : t("language.en")}
          onClick={() => setLang(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}
