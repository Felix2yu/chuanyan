// 主题状态：系统 / 亮 / 暗 + 强调色 / 字号 / 字体。
// 首屏由 app.html 的内联脚本画出（bundle 到得晚，晚一拍就是白屏闪黑），
// 这里接管之后的切换、系统偏好跟随与 theme-color 同步。
export type ThemeMode = 'system' | 'light' | 'dark';
export type ThemeAccent = 'ember' | 'amber' | 'teal' | 'indigo';
export type FontSize = 'small' | 'medium' | 'large';
export type FontFamily = 'sans' | 'serif';
export type ResolvedTheme = 'light' | 'dark';

const MODE_KEY = 'chuanyan.theme.mode';
const ACCENT_KEY = 'chuanyan.theme.accent';
const FONT_SIZE_KEY = 'chuanyan.theme.fontSize';
const FONT_FAMILY_KEY = 'chuanyan.theme.fontFamily';

const modes: ThemeMode[] = ['system', 'light', 'dark'];
const accents: ThemeAccent[] = ['ember', 'amber', 'teal', 'indigo'];
const fontSizes: FontSize[] = ['small', 'medium', 'large'];
const fontFamilies: FontFamily[] = ['sans', 'serif'];

function readMode(): ThemeMode {
  try {
    const value = localStorage.getItem(MODE_KEY) as ThemeMode | null;
    return value && modes.includes(value) ? value : 'system';
  } catch {
    return 'system';
  }
}

function readAccent(): ThemeAccent {
  try {
    const value = localStorage.getItem(ACCENT_KEY) as ThemeAccent | null;
    return value && accents.includes(value) ? value : 'ember';
  } catch {
    return 'ember';
  }
}

function readFontSize(): FontSize {
  try {
    const value = localStorage.getItem(FONT_SIZE_KEY) as FontSize | null;
    return value && fontSizes.includes(value) ? value : 'medium';
  } catch {
    return 'medium';
  }
}

function readFontFamily(): FontFamily {
  try {
    const value = localStorage.getItem(FONT_FAMILY_KEY) as FontFamily | null;
    return value && fontFamilies.includes(value) ? value : 'sans';
  } catch {
    return 'sans';
  }
}

function prefersDark(): boolean {
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

function applyTheme(
  resolved: ResolvedTheme,
  accent: ThemeAccent,
  fontSize: FontSize,
  fontFamily: FontFamily
) {
  const root = document.documentElement;
  root.dataset.theme = resolved;
  root.dataset.accent = accent;
  root.dataset.fontSize = fontSize;
  root.dataset.font = fontFamily;
  root.style.colorScheme = resolved;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute('content', resolved === 'dark' ? '#101216' : '#f1ede4');
  }
}

function persist(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // 隐私模式下可能无法持久化，当前会话仍然生效。
  }
}

class ThemeStore {
  mode = $state<ThemeMode>(readMode());
  accent = $state<ThemeAccent>(readAccent());
  fontSize = $state<FontSize>(readFontSize());
  fontFamily = $state<FontFamily>(readFontFamily());
  systemDark = $state<boolean>(prefersDark());
  /** 实际生效的亮 / 暗（mode=system 时跟随系统） */
  resolved = $derived<ResolvedTheme>(
    this.mode === 'system' ? (this.systemDark ? 'dark' : 'light') : this.mode
  );

  constructor() {
    this.#apply();
    window
      .matchMedia('(prefers-color-scheme: dark)')
      .addEventListener('change', (event: MediaQueryListEvent) => {
        this.systemDark = event.matches;
        this.#apply();
      });
  }

  #apply() {
    applyTheme(this.resolved, this.accent, this.fontSize, this.fontFamily);
  }

  setMode(next: ThemeMode) {
    this.mode = next;
    persist(MODE_KEY, next);
    this.#apply();
  }

  setAccent(next: ThemeAccent) {
    this.accent = next;
    persist(ACCENT_KEY, next);
    this.#apply();
  }

  setFontSize(next: FontSize) {
    this.fontSize = next;
    persist(FONT_SIZE_KEY, next);
    this.#apply();
  }

  setFontFamily(next: FontFamily) {
    this.fontFamily = next;
    persist(FONT_FAMILY_KEY, next);
    this.#apply();
  }
}

export const theme = new ThemeStore();
