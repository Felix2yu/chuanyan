import type { Attachment } from 'svelte/attachments';

/**
 * 把节点挂到 document.body：对话框/提示条要逃出路由容器的层叠与裁剪上下文。
 * 销毁时节点由 Svelte 自行移除，无需清理。
 */
export const portal: Attachment<HTMLElement> = (node) => {
  document.body.appendChild(node);
};
