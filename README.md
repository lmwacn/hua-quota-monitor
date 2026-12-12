# Tide

<img src="assets/tide-icon.png" alt="Tide" width="104">

一个本地优先的 Codex 额度监控工具，提供 Windows 托盘与悬浮条、macOS 菜单栏、多账号管理、Web 趋势面板和命令行查询。

> [!IMPORTANT]
> 本项目是社区工具，与 OpenAI 无隶属或官方合作关系。Codex/ChatGPT 额度查询依赖网页端接口，该接口不是公开 API，可能随时发生变化。

## 功能

- Windows 托盘与悬浮条、macOS 菜单栏共享 Go 核心，均提供「账号」「路由」「设置」三页。
- 查看多账号额度、重置倒计时、点数和重置卡。支持置顶、拖动排序、重新授权和切换登录。
- 本地网关可保留 Codex 当前的 ChatGPT 登录，按会话自动分配、轮询或加权选用账号。可查看实际路由、用量和生成速度。
- 发送前可在本机识别密钥、邮箱及个人信息。

- 将每次成功读取的额度写入本地 SQLite，按账号和额度窗口独立保存。
- 提供最近 24 小时的 Web 额度趋势，支持多账号切换。
- 页面优先读取本地缓存，再在后台并行更新实时额度。
- 读取失败时可继续展示 10 分钟内的最后一次成功数据，超时后不再显示。
- 支持查询官方 OpenAI Admin Usage/Costs API。
- 提供 JSON 输出，方便脚本和其他工具集成。

## 界面预览

### macOS 菜单栏与多账号管理

面板使用不透明白底。以下为早期界面的示例账号和模拟额度截图。

| 多账号额度 | 深色模式与低额度提醒 |
| --- | --- |
| ![浅色模式：置顶账号的周额度与重置卡倒计时，备用账号的五小时和周额度](docs/images/menubar-accounts.png) | ![深色模式：18% 周额度显示黄色仪表，耗尽的周额度显示红色 0%](docs/images/menubar-dark.png) |

点击目标账号的「切换登录」，侧边确认框会提示 Codex 将重新连接。点击「确认切换」后才会执行。

<img src="docs/images/menubar-switch.png" width="563" alt="个人账号的切换登录按钮右侧显示确认框，包含取消和确认切换选项">

### Web 额度趋势面板

![Web 额度趋势面板](docs/images/web-dashboard.png)

## 运行要求

- Windows 10/11 需 Microsoft Edge WebView2 Runtime 才能打开完整面板。macOS 菜单栏要求 macOS 12 或更高版本。两个桌面端都无需 Python。
- 额度查询默认使用 `~/.codex/auth.json`。设置了 `CODEX_HOME` 时，桌面端使用该目录中的登录文件。网页授权和接管需能找到 Codex 命令行程序。
- 单独使用 `main.py` 的命令行功能需要 Python 3.10 或更高版本。

## 快速开始

### Windows 托盘与悬浮条

在 [Windows 构建记录](https://github.com/lmwacn/codex-tide/actions/workflows/windows.yml) 中选择通过检查的构建，下载 `Tide-Windows`。解压后按架构选择 `Tide-windows-amd64.zip`（Intel/AMD x64）或 `Tide-windows-arm64.zip`，完整解压到固定目录，双击 `Tide.exe`。

升级前请退出旧版。账号、历史与悬浮条设置沿用原数据目录。左键打开面板，右键打开原生菜单。安装、迁移、登录启动和悬浮条设置见 [Windows 使用说明](docs/windows.md)。也可以在仓库根目录用 Go 1.23+ 构建两个架构的压缩包，输出位于 `dist/`。

```sh
go run ./scripts/build-windows.go
```

### Go 版 macOS 菜单栏

安装 Go 1.23 或更新版本和 Xcode Command Line Tools 后，在项目目录构建并启动：

```bash
MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1 \
  CGO_CFLAGS="-O2 -g -mmacosx-version-min=12.0" \
  go build -o /tmp/tide ./cmd/hua-quota-monitor
/tmp/tide
```

Go 版提供原生菜单栏、账号导入和网页授权、重新授权、窗口内切换登录账号，以及额度、点数和重置卡查询。它使用现有的 `~/.hua-quota` 账号存储和 SQLite 额度历史。可通过 `--account-store`、`--auth-file` 或 `--interval 2m` 调整设置。

左键打开「账号」页。账号达到 5 个时，可按名称或套餐搜索，清空搜索后可以拖动排序。置顶账号固定在首行，当前登录账号显示浅蓝底和蓝色勾。拖动其他卡片左上角的手柄可调整显示顺序，Tide 会保存排序。单周期账号显示整宽进度条，5 小时与本周额度同时存在时并排显示。剩余超过 25% 为绿色，11% 至 25% 为黄色，10% 及以下为红色。暂无数据时显示灰色进度条和横线。菜单栏和 Windows 悬浮条优先显示置顶账号的 5 小时剩余额度（含 0%）。没有该数值时显示周额度，仅有月额度时显示月额度。账号卡片显示各额度窗口的重置倒计时，悬停可查看具体重置时间。弹窗的开合动画遵循 macOS 的「减少动态效果」设置。点击套餐旁的图钉可将账号置顶并同步到菜单栏；点击「切换登录」后，重新连接提醒会贴着该按钮右侧显示，空间不足时显示在按钮左侧，点击「确认切换」后才切换账号。有重置卡时，卡片底部的数量旁显示最近一张有效卡的剩余时长，鼠标悬停可查看本地到期时间。「•••」提供点数、重置卡详情与其他账号操作。底部可添加账号，右键菜单栏图标可打开完整菜单。

「设置」页显示本地识别模型状态、Codex 接管入口和 CLI 配置状态。实际经过网关的请求可在「路由」页确认。安装了匹配的 Tide LaunchAgent 时可切换登录启动。应用包内可手动检查 GitHub 正式发行版。

### 本地网关与 Codex 接管

**保留登录并分配额度**

1. 在 Codex 中用 ChatGPT 登录。在 Tide 的「路由」页开启「本地网关」。
2. 在「账号」页勾选至少一个有可用额度的账号参与路由。只选允许处理同一批会话内容的账号。当前登录账号可以不参与路由。
3. 回到「路由」开启「接管 Codex」。Tide 通过 Codex 配置服务设置 `openai_base_url`，保留内置 `openai` 提供商和当前 `auth.json`，无需切换登录。已有其他默认提供商或自定义 OpenAI 地址时，Tide 会提示冲突并保留原配置。
4. Tide 在能确认桌面后台归属且任务空闲时自动重连，保留窗口和登录。显示「等待空闲」时，任务结束后会自动重试。重连失败可在路由页重试，无法确认后台归属时请在任务结束后手动重启 Codex。
5. 在 Codex 新建会话发送一条文本消息，核对「路由 → 最近请求」中的时间、模型和实际账号。「已配置」只表示已写入配置。「已接管」表示已成功处理过接管请求。桌面端与 CLI 共用同一 `CODEX_HOME` 时也共用此状态，旧会话、独立配置或未重载配置的客户端可能仍走原线路。

**登录账号、置顶账号和路由账号各自独立。** Codex 用当前登录身份请求模型列表。Tide 用当前登录凭据验证本机接管请求，转发模型请求时改用所分配账号的凭据。网关仅监听 `127.0.0.1:47831`。原生接管使用 `/native/v1`，独立客户端使用 `/v1` 和本机网关密钥。

**路由与隐私**

- **独立 CLI 配置**。只想让指定命令走网关时，可在「设置」选择「安装独立 CLI 配置」，运行 `codex --profile tide`，无需打开接管。
- **自动识别**。在「隐私保护」勾选「自动识别密钥和邮箱」。网关会在本机匹配常见 API 密钥、Bearer 令牌、PEM 私钥和邮箱并替换，无需配置词表。
- **大请求**。两端的普通网关请求上限为 512 MiB。Codex 原生接管按物理内存的 1/16 计算，最低 512 MiB，最高 2 GiB。传输和解压后分别检查，支持 zstd 和 gzip。zstd 的解压窗口上限为 64 MiB，流式解压后的请求可以大于此值。大于等于 1 MiB 的请求共享物理内存 1/32 的请求体预算，最低 64 MiB，超过总预算的单个请求可独占预算。此预算只统计请求体，解析和脱敏需要额外内存。等待预算超过 100 秒返回 503，读取停滞 60 秒返回 408。上游有独立的大小限制。
- **路由记录**。在 macOS 上右键菜单栏图标，展开「路由」可速览最近 5 次请求，点「查看全部路由」即可进入详情。「路由」页默认列出最近 5 次请求，点「全部」最多查看 100 条。点请求标题展开分配过程、脱敏结果、请求大小和失败原因。请求明细只保存在内存中，退出后清空。当天按本地时间统计已结束的请求，HTTP 成功率按传输未中断的 2xx 响应计算，耗时包含流式传输。本地仅保存当日汇总。
- **Token 统计**。输入和输出以完整响应的用量为准，输出包含推理。生成速度用扣除已报告推理量后的输出 Token 数除以首末输出片段的时间差，是客户端观测估值。今日平均速度按可测速请求的总生成量除以总生成时长计算。缺少用量、输出一次性抵达或没有可测时段时，速度显示「—」。升级前的请求无法补算。
- **本地识别模型**。在「隐私保护」选择 AstrLink Guard 或 OpenAI Privacy Filter，选择「不使用模型」即可关闭模型识别。两者均在本机识别模型请求文本中的个人信息，可与规则识别一起使用。首次点选会联网下载模型文件。下载或推理失败时会阻止发送。开启脱敏时，图片、文件和音频输入也会被拦下。已有自定义词表继续生效。
- AstrLink Guard 使用约 39 MB 的中英文量化模型，由内置 Go 推理引擎在 CPU 上运行。OpenAI Privacy Filter 使用约 1.6 GB 的量化模型和喜鹊的 pf-serve。下载安装会校验文件哈希，若本机已有喜鹊缓存则优先校验并复用 Privacy Filter 权重。模型实现参考[喜鹊的本地识别代码](https://github.com/yetone/magpie/tree/ba7358c3853514afc6f649ca913066d39b6d7696/internal/pii)。

Tide 只从已勾选且有可用额度数据的账号中选择。默认优先将新会话分配给正在处理的请求较少、额度余量较高的账号。在「路由」页选「轮询」可依次使用可用账号。选择「按权重」后，可在「账号」页参与路由的卡片底部用加减按钮调节权重。权重范围为 1 至 10，初始值为 1。权重为 3 和 1 的两个账号持续可用时，平滑加权轮询会按约 3∶1 分配新会话。拖动卡片只影响显示顺序。余量按各主额度窗口里最低的一项计算。同一会话优先沿用原账号。上游在生成前明确报告额度用尽或授权失效时，独立请求可转给下一个可用账号。普通限流、网络中断和已经开始的流式回复会直接反馈给客户端。

### 跨账号续接

**本地历史恢复**　遇到「缺少原账号绑定」或「原会话额度账号不可用」时，可在「路由」打开「本地历史恢复」，回到原对话重试。默认关闭。启用后，Tide 可将本机可见对话的摘录随请求发送给其他参与路由的账号。生成摘录不额外调用模型，正常请求仍消耗额度。最近请求显示「本地历史恢复」时，表示已使用摘录。

- 只用于原生接管。Tide 定期整理本地会话文件的路径索引，按需核对会话 ID 和压缩记录。支持同一会话的多个分卷，只采用唯一匹配的记录，不改写原始对话。
- 摘录保留首条目标、近期可见对话和部分工具状态，省略附件、原始工具输出和私有推理。发送前按当前脱敏设置检查。重要细节请在续接后核对。
- 遇到回滚、记录不完整或无法唯一匹配时，Tide 会放弃本地摘录。依赖原账号的文件或服务端引用仍可能阻止续接。

**跨账号摘要**　在「路由」单独开启，默认关闭。两项都开启时优先使用已有的模型摘要。此选项只用于原生接管，**会额外消耗额度**。建议在原账号仍能使用时开启。最近请求中出现「生成跨账号摘要」并成功后，原账号不可用时 Tide 可将文本摘要交给其他参与路由的账号。「跨账号摘要续接」表示本次请求使用了这份摘要。摘要可能遗漏细节，重要约束请保留在项目文档中。

- Codex 使用流式原生压缩时，Tide 将原生结果原样返回，由同一账号额外生成一份文本摘要。已压缩的旧会话也可在通过原账号成功续接后补建。短时间内重复请求会合并，失败后至少间隔 10 分钟才会再次尝试。独立的原生 `/responses/compact` 请求在开关开启时直接生成文本摘要。
- 使用缓存时，Tide 按当前脱敏设置重新检查摘要。切换账号时移除可省略的推理密文，保留用户消息和工具结果。上游在生成前明确拒绝密文时，Tide 最多在同一账号重试一次。已经输出的响应不会重发。
- 如果没有可迁移摘要，原生密文仍需能读取它的账号。没有任何归属记录时，Tide 只会尝试已参与路由且可用的当前登录账号。私有文件、服务端引用或归属冲突可能导致 409。请恢复原账号和原线路，必要时新建会话。停止接管后，直连账号也必须能读取原生密文。
- `gateway-sessions.json` 保存最多 4096 条会话绑定，24 小时未使用即失效。`gateway-checkpoints.json` 另存摘要指纹与账号归属，最多 1024 条，30 天后失效。跨账号文本摘要在本机以 AES-GCM 加密，密钥单独保存在 `gateway-summary.key`。关闭开关会停用生成和读取，已有缓存会保留到过期清理。请保护整个数据目录。

**停止与升级**

等待请求结束后，关闭「接管 Codex」、关闭网关或正常退出 Tide，即可移除接管地址。若强制终止 Tide，请重新启动后关闭接管。升级时，Tide 仅迁移与旧版恢复记录匹配的接管配置。配置冲突时请核对 Codex 设置，保留恢复记录。已绑定旧版 Tide 提供商的会话可能仍需网关，请在新会话中验证登录和线路。

### 趋势面板与本地项目同步

在桌面面板底部选择「额度趋势」。Go 核心在本机回环地址启动临时端口，再次打开时复用，退出 Tide 后关闭。正常退出 Codex 桌面端后，可在「设置」选择「同步本地项目…」。两项功能均内置于桌面应用。

也可以单独启动 Web 面板：

```bash
python main.py dashboard
```

独立 Python 面板默认监听 `127.0.0.1:48763`；端口被占用时会自动尝试后续端口。指定端口或禁止自动打开浏览器：

```bash
python main.py dashboard --port 49173
python main.py dashboard --no-open
```

## 查询 Codex 额度

```bash
python main.py codex
python main.py codex --json
```

程序默认读取 `~/.codex/auth.json`。也可以指定其他登录文件：

```bash
python main.py codex --auth-file /path/to/auth.json
```

输出包括账号实际拥有的额度窗口及重置时间、Codex plan、点数、重置卡数量与到期时间。当接口没有返回主账号的 5 小时窗口时，Web 面板会显示“5 小时·无限额”说明卡片，但不会将其作为采样写入历史。

## 多账号管理

在桌面端「账号」页可执行以下操作。

- 添加当前账号。
- 通过 Codex CLI 的浏览器登录流程添加账号。授权链接生成后，可复制到自选浏览器或点击“打开默认浏览器”，不会自动打开浏览器；等待期间再次点击网页授权入口，可重新复制、打开链接或取消授权。取消后清理本次临时凭据，不添加或覆盖账号。
- 在账号子菜单点击“重新授权…”更新失效登录态，使用原账号完成网页登录后自动刷新额度；保留账号名称、主账号设置和历史记录，登录其他账号时拒绝覆盖。
- 从其他 `auth.json` 导入账号。
- 设置菜单栏主账号和修改显示名称。
- 在每个账号的子菜单查看重置卡到期时间。
- 删除监控账号（删除本地保存的凭据和显示名称，保留历史记录；不改变 Codex 当前登录）。
- 切换 ChatGPT/Codex 当前账号。Windows 请先正常退出 Codex、ChatGPT 和相关 CLI 会话，切换后再打开客户端。

也可以通过命令行管理：

```bash
# 导入当前登录账号，并设为菜单栏主账号
python main.py account import personal --display-name "个人 Pro" --current

# 导入另一个登录文件
python main.py account import work --auth-file /path/to/auth.json

# 查看、选择和重命名账号
python main.py account list
python main.py account use work
python main.py account rename work "工作账号"

# 更新已存在账号的凭据
python main.py account import work --auth-file /path/to/auth.json --replace
```

设置“菜单栏主账号”只改变默认展示，不会切换 ChatGPT 登录。菜单中的“切换 ChatGPT 登录账号”会先保存原账号的最新登录态，再替换 `~/.codex/auth.json`。在 macOS 上，桌面已打开时，菜单栏仅重启它的 Codex 后台进程。若有正在运行的 Codex 任务，可选择「重启后台并切换」来中断任务并保留窗口，或选择「取消」让任务继续。开启自动同步时，确认框会提示桌面客户端将正常退出，同步完成后重新打开。

在 macOS 上使用 `/tmp/tide --sync-local-projects` 可开启本地项目同步。菜单栏会在桌面客户端退出后同步已在本机登录过的账号。通过菜单栏切换账号时，同步会在客户端重新打开前完成。也可单独运行 `python3 main.py sync-projects`，或加 `--watch` 持续监听退出。首次以已有本地项目置顶和手动排序的账号为基准，之后任一账号的排序和置顶改动都可以同步。自定义分组也会同步名称、分组顺序、折叠状态，以及组内本机聊天和本地项目的归属与顺序；首次优先采用当前账号已有的分组，否则采用已有分组的账号，之后支持双向改名、移动和删除。分组内的云端聊天、远程主机内容及其他账号私有内容保留在各自账号。如果多个账号在同一次同步前修改了同一项，优先采用退出时仍在使用且修改过该项的账号。各入口共用原本的磁盘目录。新版客户端中，已在本机登录过的菜单栏账号也会同步活动视图的栏目设置、置顶栏目的折叠状态和本机置顶聊天排序。本机置顶成员由客户端的共享数据库管理。云端项目、云端聊天置顶、通知与搜索缓存随账号管理。该功能依赖桌面客户端的本地状态格式，同步前会在账号存储目录中保存最近一次备份。

重新授权客户端当前账号时，也会更新 `~/.codex/auth.json`，避免旧凭据自动同步回来；重新授权其他账号只更新工具保存的凭据。

## 缓存与历史记录

运行数据默认位于 `~/.hua-quota/`：

```text
~/.hua-quota/
├── accounts/                 # 多账号凭据（Unix 目录 0700、文件 0600；Windows 使用目录 ACL）
├── state.json                # 主账号与账号索引
├── windows-widget.json       # Windows 悬浮条位置、固定状态和外观
└── usage-history.sqlite3     # 额度采样和短期缓存
```

- 每个账号、每个额度窗口分别记录，不会互相混合。
- 每次成功刷新都会留下采样，即使百分比没有变化。
- 失败刷新不会写入历史，也不会延长缓存有效期。
- 缓存有效期为 10 分钟，历史默认保留 30 天。
- SQLite 中不保存 token 或 Cookie。

Web 页面先展示 10 分钟内的 SQLite 快照，然后异步替换为实时结果。额度趋势统一在 Web 面板查看。

## OpenAI Admin API 用量与费用

复制环境变量示例并填写组织 Admin API Key：

```bash
cp .env.example .env
```

常用查询：

```bash
python main.py api --window 5h
python main.py api --window week --group-by model
python main.py api --kind costs --window month
python main.py api --window 2026-07-01..2026-07-02 --bucket 1h
python main.py api --window 5h --group-by model --json
```

`--window` 支持 `5h`、`today`、`week`、`month`、`30d` 或自定义日期范围。日期不带时区时按本机时区解释。

其他 Usage 类型：

```bash
python main.py api --kind usage --usage-type images --window week
python main.py api --kind usage --usage-type web_searches --window today --group-by model
```

可选类型包括 `completions`、`embeddings`、`moderations`、`images`、`audio_speeches`、`audio_transcriptions`、`vector_stores`、`code_interpreter_sessions`、`file_searches` 和 `web_searches`。

## 高级：探测 ChatGPT 网页接口

如果已经从浏览器导出了 Cookie，可以请求指定的 ChatGPT 网页端接口：

```bash
python main.py chatgpt \
  --url "https://chatgpt.com/your-endpoint" \
  --cookie-file ./cookies.txt
```

`cookies.txt` 支持完整 Cookie header 或 Netscape cookie 文件格式。程序会输出原始 JSON，并扫描 `quota`、`limit`、`usage`、`remaining`、`reset` 等疑似额度字段。

## 数据与安全

- Web 服务默认只监听本机回环地址 `127.0.0.1`，不要在不可信网络中改为公开监听地址。
- `auth.json`、`.env`、Cookie 和 `~/.hua-quota/accounts/` 都包含敏感信息，不要提交到 Git、上传日志或发送给他人。
- 网页授权在一次性隔离目录中执行，成功或失败后都会清理；应用不会读取你的账号密码。
- 发现安全问题时，请参阅 [SECURITY.md](SECURITY.md)，不要在公开 Issue 中粘贴凭据。

## 开发

```bash
python -m py_compile main.py src/*.py tests/*.py
python -m unittest discover -s tests -v
```

两个桌面端的测试与打包命令见 [贡献指南](CONTRIBUTING.md)。

- `cmd/hua-quota-monitor/` 包含桌面端共享的 Go 核心，负责账号、额度、网关、脱敏、趋势面板和项目同步。
- `panel_darwin.m` 实现 macOS 的 AppKit 面板。`tray_windows.go`、`webview_windows.go` 和 `winui/` 实现 Windows 托盘、悬浮条和内嵌面板。
- `internal/guard/` 包含 AstrLink Guard 本地推理代码。
- `main.py` 与 `src/` 保留独立的 Python 命令行工具。

欢迎提交 Issue 和 Pull Request。参与开发前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## License

[MIT](LICENSE) © 2026 田小檬
