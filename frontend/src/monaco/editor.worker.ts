// Monaco 编辑器 worker 的本地包装：让 Vite 以 ?worker 完整打包 worker 依赖图
// （monaco exports map 与裸子路径导入冲突，故使用相对文件路径绕过）。
import '../../node_modules/monaco-editor/esm/vs/editor/editor.worker.js';
