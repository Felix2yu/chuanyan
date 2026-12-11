import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

export type ThemeMode = "system" | "light" | "dark";
export type ThemeAccent = "ember" | "amber" | "teal" | "indigo";
export type ResolvedTheme = "light" | "dark";

interface ThemeContextValue {
  mode: ThemeMode;
  accent: ThemeAccent;
  resolved: ResolvedTheme;
  setMode: (mode: ThemeMode) => void;
  setAccent: (accent: ThemeAccent) => void;
}

const MODE_KEY = "chuanyan.theme.mode";
const ACCENT_KEY = "chuanyan.theme.accent";

const modes: ThemeMode[] = ["system", "light", "dark"];
const accents: ThemeAccent[] = ["ember", "amber", "teal", "indigo"];

const ThemeContext = createContext<ThemeContextValue | null>(null);

function readMode(): ThemeMode {
  try {
    const value = localStorage.getItem(MODE_KEY) as ThemeMode | null;
    return value && modes.includes(value) ? value : "system";
  } catch {
    return "system";
  }
}

function readAccent(): ThemeAccent {
  try {
    const value = localStorage.getItem(ACCENT_KEY) as ThemeAccent | null;
    return value && accents.includes(value) ? value : "ember";
  } catch {
    return "ember";
  }
}

function prefersDark(): boolean {
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function applyTheme(resolved: ResolvedTheme, accent: ThemeAccent) {
  const root = document.documentElement;
  root.dataset.theme = resolved;
  root.dataset.accent = accent;
  root.style.colorScheme = resolved;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) {
    meta.setAttribute("content", resolved === "dark" ? "#101216" : "#f1ede4");
  }
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setModeState] = useState<ThemeMode>(readMode);
  const [accent, setAccentState] = useState<ThemeAccent>(readAccent);
  const [systemDark, setSystemDark] = useState(prefersDark);

  const resolved: ResolvedTheme = mode === "system" ? (systemDark ? "dark" : "light") : mode;

  useEffect(() => {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const handleChange = (event: MediaQueryListEvent) => setSystemDark(event.matches);
    media.addEventListener("change", handleChange);
    return () => media.removeEventListener("change", handleChange);
  }, []);

  useEffect(() => {
    applyTheme(resolved, accent);
  }, [resolved, accent]);

  const setMode = useCallback((next: ThemeMode) => {
    setModeState(next);
    try {
      localStorage.setItem(MODE_KEY, next);
    } catch {
      // 隐私模式下可能无法持久化，当前会话仍然生效。
    }
  }, []);

  const setAccent = useCallback((next: ThemeAccent) => {
    setAccentState(next);
    try {
      localStorage.setItem(ACCENT_KEY, next);
    } catch {
      // 同上。
    }
  }, []);

  const value = useMemo<ThemeContextValue>(
    () => ({ mode, accent, resolved, setMode, setAccent }),
    [mode, accent, resolved, setMode, setAccent],
  );

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeContextValue {
  const context = useContext(ThemeContext);
  if (!context) {
    throw new Error("useTheme 必须在 ThemeProvider 内使用");
  }
  return context;
}
