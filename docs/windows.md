# Tide for Windows

Windows 和 macOS 共享 Go 核心。Windows 版使用原生托盘、悬浮条和内嵌 WebView2 面板，无需安装 Python、Tk 或 uv。

## 安装与升级

1. 在 Windows 10/11 上按系统架构选包。Intel 和 AMD 的 64 位电脑选 `Tide-windows-amd64.zip`，Windows on ARM 选 `Tide-windows-arm64.zip`。可在 [Windows 构建记录](https://github.com/lmwacn/codex-tide/actions/workflows/windows.yml) 下载对应提交的 `Tide-Windows` 构建产物，解压后再选择其中一个 ZIP。
2. 先从托盘退出旧版。将所选 ZIP 完整解压到固定的用户目录，双击 `Tide.exe`。若看不到图标，请展开任务栏的隐藏图标。
3. 左键单击托盘图标或悬浮条打开面板。若提示缺少 WebView2，请安装 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。右键托盘仍可使用原生菜单。
4. 按需在「设置」开启「登录时启动」。该选项仅为当前 Windows 用户登记程序路径。移动安装目录前请先关闭此选项，移动后再开启。若以前手动添加过旧版启动项，请停用旧项，避免重复启动。

默认沿用 `%USERPROFILE%\.hua-quota` 中的账号、历史和 `windows-widget.json`。若旧版使用了自定义目录，请继续指定同一目录。源码中的 `启动Windows悬浮条.vbs` 和 `python main.py widget` 仅用于启动项目根目录或 `dist` 中的 `Tide.exe`，优先使用根目录的文件。

## 使用

- **账号**　图钉决定顶部展示，拖动卡片手柄调整顺序。两者都不改变路由权重。添加账号可导入当前登录或其他登录文件。网页授权和接管需要可用的 Codex CLI。
- **路由**　先在 Codex 登录 ChatGPT，再开启「本地网关」，在「账号」中勾选至少一个有额度的参与账号，最后开启「接管 Codex」。新建会话发送一条文本消息，在「最近请求」核对模型、实际分配账号、结果和速度。「已配置」表示配置已写入，成功处理接管请求后才会显示「已接管」。
- **本地历史恢复**　在「路由」按需开启，默认关闭。原账号不可用时，可在原会话重试。Tide 会将核对过的可见对话摘录随请求发给参与账号，不额外调用模型。
- **跨账号摘要**　在「路由」页按需开启，默认关闭。原生压缩时会额外消耗额度，由原账号生成文本摘要。建议在额度耗尽前开启。若没有可用摘要或仍依赖私有引用，可能需要恢复原账号。[续接条件与本机存储](../README.md#跨账号续接)
- **保留登录**　接管沿用 Codex 的 OpenAI 提供商，只调整其请求地址。当前登录账号可以不参与路由。切换接管时，Tide 在确认后台归属并等待任务空闲后自动重连。若无法确认归属，请在任务结束后手动重启 Codex。旧会话或独立配置可能沿用原线路。关闭接管前请等待请求结束，关闭后新建会话验证直连。若提示配置冲突，请先核对 Codex 配置并保留 Tide 的恢复记录。
- **切换登录**　只有要改变 Codex 本身的登录账号时才需要此操作。请保存工作，等任务完成后正常退出 Codex、ChatGPT 和相关 CLI 会话，确认切换后再打开客户端。Tide 不会强制结束任务。
- **设置**　可配置隐私保护、悬浮条和登录启动。首次选择本地识别模型需要联网下载资源。AstrLink Guard 由 Go 核心在本地 CPU 上运行。OpenAI Privacy Filter 在 Windows 依赖 x64 版 pf-serve，ARM64 电脑需要 Windows 11 的 x64 仿真支持。
- **悬浮条**　关闭「固定当前位置」后可拖动，松手保存位置。隐藏后可右键托盘重新显示。悬浮条覆盖任务栏时不会为系统图标预留位置。
- **本地数据**　「额度趋势」在浏览器打开本机面板。手动「同步本地项目」前请正常退出 Codex 桌面端。

## 可选启动参数

默认每 60 秒刷新主账号。已设置 `CODEX_HOME` 时从该目录读取 `auth.json`。未设置时默认读取用户目录下的 `.codex\auth.json`。以下 PowerShell 示例使用自定义刷新间隔和明确指定的本地路径。

```powershell
.\Tide.exe --interval 2m --auth-file "$HOME\.codex\auth.json" --account-store "$HOME\.hua-quota"
```

登录启动项仅记录可执行文件路径。使用自定义参数时请自行保留带参数的启动方式。账号目录、登录文件和网关密钥请保存在只有本人能访问的目录中，不要上传到 Issue 或日志。
