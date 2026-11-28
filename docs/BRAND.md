# PgPilot 品牌资源

<p><img src="logo-lockup.png" alt="PgPilot — PostgreSQL, with a pilot." width="620"></p>

## 标识

PgPilot 的标记由两个元素组成：

- **P**：PgPilot / PostgreSQL 的首字母，使用冰白渐变，代表数据库工作台。
- **青色纸飞机/罗盘针**：位于 P 的字怀内，指向右上，代表“Pilot”的导航与起飞，也暗示 SQL 光标。

主色：

| 用途 | 色值 |
| --- | --- |
| 深海军蓝背景 | `#14263f` → `#060c16` |
| P 主体 | `#ffffff` → `#b7e1ff` |
| 导航青 | `#56e6ff` |
| 深青折面 | `#11a5e0` |

## 文件

| 文件 | 用途 |
| --- | --- |
| [logo-lockup.png](logo-lockup.png) | README / 文档用横版组合标志（1600×400） |
| [logo-icon.png](logo-icon.png) | 透明圆角方形标志（512×512） |
| [../frontend/public/logo.svg](../frontend/public/logo.svg) | 矢量标志，应用内工具栏、空状态与 favicon 共用 |
| [../build/appicon.png](../build/appicon.png) | 主图标源文件（1024×1024，透明圆角） |
| [../build/windows/icon.ico](../build/windows/icon.ico) | Windows 多尺寸 ICO（exe、任务栏、Alt+Tab、安装包） |
| [../build/darwin/icons.icns](../build/darwin/icons.icns) | macOS 应用图标 |
| [../build/ios/icon.png](../build/ios/icon.png) | iOS 应用图标 |
| `build/android/.../ic_launcher*.png` | Android 启动图标（方形/圆形） |

## 使用规范

- 最小显示尺寸：标记不小于 16×16 px；组合标志宽度建议不小于 240 px。
- 保持四周留白，至少为标记边长的 1/8；不要裁切圆角或压扁。
- 标记应放在深色底上；浅色底请使用完整的深色圆角方形图标，不要只取白色 P。
- 不要在标记上叠加文字、阴影或额外图形；应用内统一使用 `logo.svg`。
