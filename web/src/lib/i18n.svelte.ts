// 界面语言状态（替代 I18nProvider）：locale 是 $state，messages 查表原样保留。
import {
  detectLang,
  htmlLang,
  persistLang,
  setActiveLang,
  translate,
  type Lang,
  type MessageKey,
  type MessageVars
} from '../i18n/messages';

class I18nStore {
  lang = $state<Lang>(detectLang());

  constructor() {
    // 同步非组件模块（format、api 等）读取的当前语言。
    setActiveLang(this.lang);
    this.#syncDocument();
  }

  setLang(next: Lang) {
    if (next === this.lang) return;
    this.lang = next;
    setActiveLang(next);
    persistLang(next);
    this.#syncDocument();
  }

  #syncDocument() {
    document.documentElement.lang = htmlLang(this.lang);
    document.title = translate('app.title');
    const description = document.querySelector('meta[name="description"]');
    if (description) description.setAttribute('content', translate('app.description'));
  }
}

export const i18n = new I18nStore();

/**
 * 模板与派生值里的翻译入口：先读 i18n.lang 建立依赖，切语言时全站重渲染；
 * translate 本身读模块级当前语言，两者由 setLang 保持同步。
 */
export function t(key: MessageKey, vars?: MessageVars): string {
  void i18n.lang;
  return translate(key, vars);
}
