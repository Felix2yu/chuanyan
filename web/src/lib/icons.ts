// 手写 SVG 图标路径（原样迁自 Icons.tsx，仅改变组件外壳为 Icon.svelte）。
// 路径数据是静态可信内容，{@html} 直接注入，不经过 DOMPurify。

export const iconPaths = {
  Inbox: `
    <path d="M4 5.5h16v13H4z" />
    <path d="M4 13h4.2l1.8 2.5h4l1.8-2.5H20" />
  `,
  Hash: `
    <path d="M5 9h14M4 15h14" />
    <path d="M10 4 8 20M16 4l-2 16" />
  `,
  Key: `
    <circle cx="8" cy="15.5" r="3.5" />
    <path d="m11 12.5 8-8m-3 3 2 2m-4 0 2 2" />
  `,
  Branch: `
    <circle cx="6" cy="5" r="2" />
    <circle cx="18" cy="7" r="2" />
    <circle cx="6" cy="19" r="2" />
    <path d="M6 7v10M8 17c4.5 0 4.5-8 8-8" />
  `,
  Send: `
    <path d="m4 11.5 16-7.5-5.5 16-3-6.5L4 11.5Z" />
    <path d="m11.5 13.5 3.5-3.5" />
  `,
  Sliders: `
    <path d="M4 7h10M18 7h2M4 17h3M11 17h9" />
    <circle cx="16" cy="7" r="2" />
    <circle cx="9" cy="17" r="2" />
  `,
  Sun: `
    <circle cx="12" cy="12" r="4" />
    <path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6 7 7M17 17l1.4 1.4M18.4 5.6 17 7M7 17l-1.4 1.4" />
  `,
  Moon: `
    <path d="M19 14.5A7.5 7.5 0 0 1 9.5 5a7.5 7.5 0 1 0 9.5 9.5Z" />
  `,
  Monitor: `
    <rect x="3.5" y="4.5" width="17" height="12" rx="2" />
    <path d="M9 20h6M12 16.5V20" />
  `,
  LogOut: `
    <path d="M10 5H5v14h5" />
    <path d="M14 8.5 17.5 12 14 15.5M9 12h8.5" />
  `,
  Eye: `
    <path d="M2.8 12S6.3 6.5 12 6.5 21.2 12 21.2 12 17.7 17.5 12 17.5 2.8 12 2.8 12Z" />
    <circle cx="12" cy="12" r="2.6" />
  `,
  EyeOff: `
    <path d="m4 4 16 16M9.8 6.9A8.9 8.9 0 0 1 12 6.5c5.7 0 9.2 5.5 9.2 5.5a15 15 0 0 1-2.7 3.2M6.3 8.2A15.5 15.5 0 0 0 2.8 12S6.3 17.5 12 17.5c1 0 2-.2 2.8-.6" />
  `,
  Wifi: `
    <path d="M4 9.5a12 12 0 0 1 16 0M7 13a7.5 7.5 0 0 1 10 0M10 16.5a3 3 0 0 1 4 0" />
    <circle cx="12" cy="19" r=".6" fill="currentColor" stroke="none" />
  `,
  WifiOff: `
    <path d="m4 4 16 16M8.5 13.7a7.5 7.5 0 0 1 2-1.2M4 9.5a12 12 0 0 1 3.4-2M13 7.1a12 12 0 0 1 7 2.4M10 16.5a3 3 0 0 1 3.2-.3" />
    <circle cx="12" cy="19" r=".6" fill="currentColor" stroke="none" />
  `,
  Refresh: `
    <path d="M20 11a8 8 0 1 0-.6 4.5" />
    <path d="M20 4v7h-7" />
  `,
  ArrowRight: `
    <path d="M4.5 12h15M13.5 6l6 6-6 6" />
  `,
  Shield: `
    <path d="M12 3.5 19 6v5.5c0 4.4-3 7.5-7 9-4-1.5-7-4.6-7-9V6l7-2.5Z" />
    <path d="m9 12 2 2 4-4.5" />
  `,
  Search: `
    <circle cx="11" cy="11" r="6.5" />
    <path d="m16 16 4 4" />
  `,
  Close: `
    <path d="m6 6 12 12M18 6 6 18" />
  `,
  Pin: `
    <path d="M9.5 3.5h5l-.7 5.2 3.2 3.1H7l3.2-3.1-.7-5.2Z" />
    <path d="M12 11.8V20" />
  `,
  Check: `
    <path d="m5 12.5 4.5 4.5L19 7" />
  `,
  Trash: `
    <path d="M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 12.5h9L17.5 7" />
    <path d="M10.5 10.5v5.5M13.5 10.5v5.5" />
  `,
  Copy: `
    <rect x="9" y="9" width="10.5" height="10.5" rx="2.2" />
    <path d="M15 6.5A2.5 2.5 0 0 0 12.5 4H6.5A2.5 2.5 0 0 0 4 6.5v6A2.5 2.5 0 0 0 6.5 15" />
  `,
  External: `
    <path d="M13.5 4.5H19V10" />
    <path d="M19 4.5 11 12.5" />
    <path d="M18 14.5v3A2 2 0 0 1 16 19.5H6a2 2 0 0 1-2-2v-10a2 2 0 0 1 2-2h3" />
  `,
  File: `
    <path d="M7 3.5h6.5L18.5 8v12.5H7z" />
    <path d="M13.5 3.5V8h5" />
  `,
  Clock: `
    <circle cx="12" cy="12" r="8" />
    <path d="M12 7.5V12l3 2" />
  `,
  Plus: `
    <path d="M12 5v14M5 12h14" />
  `,
  Pencil: `
    <path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3Z" />
    <path d="m13.5 6.5 3 3" />
  `,
  Play: `
    <path d="M8 5.5 18 12 8 18.5v-13Z" />
  `,
  Alert: `
    <path d="M12 4 21 19.5H3L12 4Z" />
    <path d="M12 9.5v4M12 16.5v.5" />
  `
} as const;

export type IconName = keyof typeof iconPaths;
