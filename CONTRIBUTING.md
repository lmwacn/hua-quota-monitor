# 贡献指南

感谢你参与 Tide。

## 开始开发

1. Fork 仓库并从 `main` 创建分支。
2. 两个桌面端使用 Go 1.23 或更新版本。macOS 需 Xcode Command Line Tools，Windows 的完整面板需 Microsoft Edge WebView2 Runtime。
3. 账号、额度、网关、脱敏、趋势和项目同步逻辑放在 `cmd/hua-quota-monitor/` 的共享 Go 核心。平台代码只处理系统能力和界面。修改共享逻辑时同时检查 AppKit 和 Windows 的 `winui/`。
4. 修改后运行受影响入口的测试。Python 3.10+ 只用于独立命令行工具及其测试。

### macOS 菜单栏

```bash
export MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1
go vet ./...
go test ./...
go build -o /tmp/tide ./cmd/hua-quota-monitor
```

### Windows 托盘与悬浮条

在 Windows 上执行以下 PowerShell 命令。GitHub Actions 的 `Windows` 工作流也会执行检查、测试和打包。

```powershell
$env:CGO_ENABLED = "0"
go vet ./...
go test -timeout 5m ./...
go run ./scripts/build-windows.go
```

最后一条命令也可在 macOS 仓库根目录运行。首次打包需联网获取依赖和指定版本的资源工具。脚本将图标嵌入两个架构的可执行文件，生成 `dist/Tide-windows-amd64.zip` 与 `dist/Tide-windows-arm64.zip`，并为旧启动入口保留 x64 版 `dist/Tide.exe`。每个压缩包包含 Windows 说明和许可证。

交叉编译后仍须在 Windows 实测托盘、悬浮条、面板交互与登录启动。涉及接管时，核对启用前后的 ChatGPT 身份、实际路由账号、关闭后的直连状态和配置恢复。使用隔离的测试账号及数据目录。

### Python 命令行

```bash
python3 -m py_compile main.py src/*.py tests/*.py
python3 -m unittest discover -s tests -v
```

## 提交 Pull Request

- 每个 Pull Request 聚焦一个问题。
- 说明行为变化、验证方式和可能的兼容性影响。
- 功能变化需要同步更新 README 或相关说明。
- 不要提交真实的 `auth.json`、Cookie、API Key、SQLite 数据库或包含账号信息的截图。
- 新增业务逻辑时请补充自动化测试。

## 报告问题

Issue 中请包含运行环境、复现步骤、预期行为和实际行为。日志与截图需要先删除邮箱、账号 ID、token、Cookie 和本机路径等敏感信息。
