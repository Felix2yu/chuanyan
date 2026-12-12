import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import {
  detectLang,
  htmlLang,
  persistLang,
  setActiveLang,
  translate,
  type Lang,
  type MessageKey,
  type MessageVars,
} from "./messages";

interface I18nContextValue {
  lang: Lang;
  setLang: (lang: Lang) => void;
  t: (key: MessageKey, vars?: MessageVars) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(() => detectLang());

  // 同步非组件模块（format、api 等）读取的当前语言。
  setActiveLang(lang);

  useEffect(() => {
    setActiveLang(lang);
    persistLang(lang);
    document.documentElement.lang = htmlLang(lang);
    document.title = translate("app.title");
    const description = document.querySelector('meta[name="description"]');
    if (description) description.setAttribute("content", translate("app.description"));
  }, [lang]);

  const setLang = useCallback((next: Lang) => {
    setLangState(next);
  }, []);

  // translate 读取模块级当前语言，因此 t 可以保持稳定引用，避免回调里拿到旧语言。
  const t = useCallback((key: MessageKey, vars?: MessageVars) => translate(key, vars), []);

  const value = useMemo<I18nContextValue>(() => ({ lang, setLang, t }), [lang, setLang, t]);

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nContextValue {
  const context = useContext(I18nContext);
  if (!context) {
    throw new Error("useI18n 必须在 I18nProvider 内使用");
  }
  return context;
}
