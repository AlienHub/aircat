# AirCat

AirCat 应用版本固定为 `0.1.0`。修改功能、界面或重新打包时继续使用该版本，只有用户明确要求时才更新。npm、Cargo、Tauri 和 macOS 应用包的版本应一致。

Agent 包各自的版本以源包清单为准。

桌面主线使用 Tauri + React，核心服务使用 Go。新功能优先采用跨平台实现，系统集成按平台隔离。日常功能开发以这条主线为准，`macos/` 中的 SwiftUI 原型仅供参考。

界面图标只用 [Lucide](https://lucide.dev/)。桌面从 `lucide-react` 引入组件；`web/` 使用同一版本、同一图标名的 Lucide SVG。不要手绘图标、用字符充当图标，或再引入其它图标库。应用包图标（`.icns`、打包用 png）不在此列。
