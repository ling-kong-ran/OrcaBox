# OrcaBox 整体架构与详细设计文档

> **项目目标**：打造面向非技术用户的极简跨网 AI 助手一键打包与离线部署工具。通过**外网打包**与**内网安装**两个独立轻量单文件应用，以 **Orca** 作为统一图形化工作台，自动完成热门 CLI Agent、Skills 与 MCP 的离线部署、配置适配与持续增量更新。

---

## 1. 产品定位与核心原则

1. **极致简洁、非技术友好**
   - 底层享受热门 CLI Agent（Claude Code、Codex、Pi、OpenCode、Antigravity、DeepSeek Harness 等）的能力红利，前台默认集成 **Orca 图形工作台**，彻底屏蔽黑框终端。
   - 界面零技术黑话（不暴露 JSON/TOML、SHA-256、npx 依赖、运行时路径等复杂概念；技术日志默认折叠，仅在 IT 排查时展开）。
2. **硬盘占用极小、双击即用**
   - 采用 **Go 单文件编译 + `//go:embed` 零框架前端**，单个可执行文件仅 **~7–8 MB**，无需安装，零前置运行环境（不依赖系统预装 Node/Python/WebView2）。
   - 双击启动本机 HTTP 服务，使用 Edge/Chrome `--app` 打开独立窗口。窗口连接在页面暂停时保持服务运行，最后一个窗口关闭后自动退出。
3. **双应用物理隔离 + 双角色分层 + 全平台支持**
   - 拆分为两个独立分发的跨平台单文件应用：**`OrcaBox-Packer`**（仅外网用）与 **`OrcaBox-Installer`**（仅内网用），同时支持 **Windows (`amd64`)、macOS (`arm64` / `amd64`)、Linux (`amd64` / `arm64`)**。
   - 管理员负责定义并持久化「内置技能包（Skills）与内置 MCP」并固化生成单文件分发应用；使用者拿到应用后**无需关心内置项**，同时在内外网两端均保留独立的「我的自定义技能 / MCP」入口。
4. **持续离线更新无痛闭环**
   - 支持外网生成「完整离线包」或「轻量更新包」，内网自动识别本机已安装版本进入**更新模式**，自动保留 API 密钥、内网网关与用户个人扩展，并支持原子备份与一键回滚。

---

## 2. 前期调研结论

### 2.1 动态同步 Orca 官网支持列表（不写死）

实测 Orca 官网长期维护两个机器可读、无需鉴权的原始 Markdown 接口（HTTP 200 直出）：
- **`https://orca.dev/docs/agents/supported.md`**：标准 Markdown 表格，实时列出 Orca 预置支持的 40+ 个 CLI Agent（包含 Claude Code、Codex、Pi、OpenCode、Antigravity、DeepSeek Harness、Kimi、Qwen Code、Cursor CLI、Grok、GitHub Copilot CLI、OMP、Muse Code、Droid、MiniMax Code、Goose、Hermes、Kiro、CodeBuddy、Trae、ZCode、OpenClaw 等）。
- **`https://orca.dev/docs/agents/native-chat.md`**：实时标注哪些 Agent 原生支持 **Orca 图形化对话界面（Structured Chat）**。

**策略**：
- 外网打包端按本地缓存 TTL（默认 **24 小时**）在启动时后台自动静默刷新，也支持手动点击「同步 Orca 官网」立即拉取；网络异常时无感回落本地缓存兜底；
- 按上游条目的停用标记过滤，别名、支持平台和推荐卡片由打包配方提供。
- 首页默认仅精选展示 6 个支持图形对话的热门助手，点击「查看全部」可搜索筛选全部 Orca 支持列表；
- 目录展示层与离线抓取配方层（`recipes/agents.json`）解耦，支持热更新与 npm 包名自动提取兜底。

### 2.2 能力分发机制实测：复用 Orca 原生机制，大幅减负

经实测本地 `orca.exe` 及 Orca 官方最新规范（`plugin-manifest.md`、`mcp-servers.md`、`skills.md`），**我们不需要为 40+ 个 Agent 各自手写易碎的 JSON / TOML / JSONC 配置文件改写器**，三类能力的分发均可极大简化：

| 能力类型 | Orca 原生支持现状（已实测） | OrcaBox 落地策略 |
| :--- | :--- | :--- |
| **MCP 分发** | **已原生支持统一分发！** Orca `v1.4.276+` 支持声明式本地插件 `orca-plugin.json` 中的 `contributes.mcpServers`，安装后由 Orca 自动注入给其启动的所有 Agent（自动消化 Claude JSON / Codex TOML / OpenCode JSONC 等一切差异）。CLI 提供 `orca plugin install <目录> --approve` 与 `orca mcp list --json` | 内网安装器将所有内置 + 个人 MCP（离线物化后的本地绝对路径或内网 HTTP/SSE 地址）生成一份极简的声明式 **`orca-plugin.json`**，调用一次 `orca plugin install` 即可一键分发给全部 Agent，且天然支持更新与回滚 |
| **Skills 分发** | `orca skills install` 用于官方内置技能。团队技能复用 [Orca 的技能发现目录](https://github.com/stablyai/orca/blob/v1.4.327/src/shared/skills/installation/skill-install-providers.ts) | 按完整启动目录为共享和独立技能路径建链接，保留个人同名目录 |
| **模型网关与 API 密钥** | Orca 通过本机设置接口管理各助手的启动环境和默认模型 | 共用服务地址与密钥，保留 `bin/` 启动器。按内置配置规则同步受支持助手的用户设置 |

> **关键离线避坑**：社区 MCP 普遍采用 `npx -y ...` 或 `uvx ...`，在纯断网内网必然失败。外网打包引擎必须在打包阶段将其**物化（Materialize）**为完整离线目录（预装 `node_modules` 或离线 Python wheels），内网生成 `orca-plugin.json` 时将 `command`/`args` 自动指向本地便携运行时与物化入口绝对路径。

### 2.3 主流 Orca 支持 Agent 离线抓取配方清单（已实测调研，直接写入 `recipes/agents.json`）

调研结果显示：**Orca 桌面端**有官方固定跨平台直链，且 **19 个主流热门 Agent 中有 16 个均可通过标准 npm 离线物化引擎（配合 Portable Node.js ≥ 22.20）一次全量打通**，无需逐个写特殊下载逻辑：

#### A. Orca 桌面端官方离线直链（固定 `latest` 地址）
| 平台 / 架构 | 官方直链 | 备注 |
| :--- | :--- | :--- |
| Windows x64 | `https://github.com/stablyai/orca/releases/latest/download/orca-windows-setup.exe` | CLI 名为 `orca` |
| Windows arm64 | `https://github.com/stablyai/orca/releases/latest/download/orca-windows-setup-arm64.exe` | CLI 名为 `orca` |
| macOS arm64 | `https://github.com/stablyai/orca/releases/latest/download/orca-macos-arm64.dmg` | CLI 名为 `orca` |
| macOS x64 | `https://github.com/stablyai/orca/releases/latest/download/orca-macos-x64.dmg` | CLI 名为 `orca` |
| Linux x64 | `https://github.com/stablyai/orca/releases/latest/download/orca-linux.AppImage` | **Linux 宿主机 CLI 名为 `orca-ide`** |
| Linux arm64 | `https://github.com/stablyai/orca/releases/latest/download/orca-linux-arm64.AppImage` | **Linux 宿主机 CLI 名为 `orca-ide`** |

#### B. 主流 Agent 离线抓取配方（覆盖 19 个热门 Agent，含图形 Chat UI 标记）
| Agent ID | 显示名称 | Orca 图形对话 | 离线抓取策略 | 官方包名 / 下载源 | 可执行命令 |
| :--- | :--- | :---: | :--- | :--- | :--- |
| `claude-code` | Claude Code | ✓ | `npm_bundle` | `@anthropic-ai/claude-code` | `claude` |
| `codex` | Codex | ✓ | `npm_bundle` / Release | `@openai/codex` (`openai/codex`) | `codex` |
| `pi` | Pi | ✓ | `npm_bundle` | `@earendil-works/pi-coding-agent` (Node ≥ 22.19) | `pi` |
| `opencode` | OpenCode | ✓ | `npm_bundle` / Release | `@opencode/cli` (`anomalyco/opencode`) | `opencode` |
| `deepseek-harness` | DeepSeek Harness | ✓ | `npm_bundle` | `@deepseek-ai/dsh` | `dsh` |
| `qwen-code` | Qwen Code | ✓ | `npm_bundle` | `@qwen-code/qwen-code` | `qwen` |
| `kimi` | Kimi Code CLI | ✓ | `npm_bundle` | `@moonshot-ai/kimi-code` (Node ≥ 22.19) | `kimi` |
| `minimax-code` | MiniMax Code | ✓ | `npm_bundle` | `@minimax-ai/code` | `mcode` |
| `grok` | Grok | ✓ | `npm_bundle` | `@xai-official/grok` | `grok` |
| `copilot` | GitHub Copilot CLI | ✓ | `npm_bundle` | `@github/copilot` (Node ≥ 22) | `copilot` |
| `droid` | Droid (Factory) | ✓ | `npm_bundle` / Script | `droid` (`app.factory.ai/cli`) | `droid` |
| `kilocode` | Kilo Code CLI | ✓ | `npm_bundle` | `@kilocode/cli` | `kilo` |
| `omp` | OMP (Oh My Pi) | ✓ | `npm_bundle` / Script | `@oh-my-pi/pi-coding-agent` (`omp.sh`) | `omp` |
| `codebuddy` | CodeBuddy | — | `npm_bundle` | `@tencent-ai/codebuddy-code` | `codebuddy` |
| `qoder` | Qoder CLI | — | `npm_bundle` / Script | `@qoder-ai/qodercli` (`qoder.com/install`) | `qoder` |
| `cline` | Cline CLI | — | `npm_bundle` | `cline` | `cline` |
| `goose` | Goose | ✓ | `github_release` | `aaif-goose/goose` Releases | `goose` |
| `hermes` | Hermes | ✓ | `python_wheel` | PyPI `hermes-agent` (`uv` 离线打包) | `hermes` |
| `antigravity` | Antigravity | ✓ | `installer_capture` | `https://antigravity.google/cli/install.ps1` / `.sh` | `agy` |
| `cursor-cli` | Cursor CLI | ✓ | `installer_capture` | `https://cursor.com/install` | `cursor-agent` |
| `kiro` | Kiro | ✓ | `installer_capture` | `https://cli.kiro.dev/install.ps1` / `install` | `kiro-cli` |
| `muse-code` | Muse Code | ✓ | `installer_capture` | `https://dev.meta.ai/install.ps1` / `.sh` | `muse` |

> **零硬编码版本号原则（动态解析最新版本）**：`recipes/agents.json` 中**绝不写死任何版本号**，只存“去哪找最新版的解析规则”，外网打包时实时拉取最新版并将解析出的真实版本号写入 `manifest.json`（供内网端比对升级）：
> - **Orca Desktop**：`releases/latest/download/...` 永久最新直链 + 读取 302 重定向目标 Tag 获取真实版本号（规避 GitHub API 匿名限流）；
> - **npm 类（16 个 Agent + JS MCP）**：仅存包名（如 `@earendil-works/pi-coding-agent`），打包时查询 `registry.npmjs.org/<pkg>/latest` 自动获取最新版本号与 tarball；
> - **GitHub Release 类（如 Goose）**：仅存 `owner/repo` + 平台资产文件名正则模板，动态解析最新 Release Tag 与对应架构资产链接；
> - **PyPI / Python 类（如 Hermes）**：仅存包名，通过 `pypi.org/pypi/<pkg>/json` / `uv` 动态拉取最新版；
> - **便携运行时**：Node.js 动态查 `nodejs.org/dist/index.json` 自动选取最新 `v22.x` LTS，`uv` 动态解析 `astral-sh/uv` 最新 Release；
> - **安装脚本类（Antigravity / Cursor / Kiro / Muse）**：脚本入口本身即最新版，外网隔离捕获后通过 `<bin> --version` 提取实际版本号写入 `manifest.json`。
>
> **兜底机制**：上述 22 个热门 Agent 配方在 Phase 1 即直接写入 `recipes/agents.json`；当 Orca 官网新增未收录的新 Agent 时，外网打包器自动尝试解析 `supported.md` 备注中的 `npm install -g <pkg>` 命令作为兜底，也可由管理员在 UI 补充包名后持久化。

---

## 3. 双应用与双角色工作流

### 3.1 两个独立分发的应用（全平台）

| 应用产物 | 适用环境 | 核心职责 | 体积目标 |
| :--- | :--- | :--- | :--- |
| **`OrcaBox-Packer`**（`.exe` / macOS / Linux） | 仅外网 | 同步 Orca 目录 → 选择 AI 助手（+ 可选外网内置或个人扩展）→ 按目标 OS/Arch 离线物化并生成完整包或轻量更新包 `.zip` | ~7–9 MB |
| **`OrcaBox-Installer`**（`.exe` / macOS / Linux） | 仅内网 | 管理员固化内网团队扩展与内网网关 → 使用者选择外网带入的 `.zip` 一键安装或增量更新，自动融合内网内置与个人扩展 | ~7–9 MB |

### 3.2 跨网交付与独立升级流程

```mermaid
flowchart LR
    subgraph Online["外网环境 (OrcaBox-外网打包.exe)"]
        O1["动态同步 Orca 官网目录"] --> O2["选 AI 助手 + 可选个人扩展"]
        O2 --> O3["离线物化运行时 / Agent / MCP"]
        O3 --> O4["产出离线包或增量更新包 .zip"]
    end

    subgraph IntranetAdmin["内网管理员 (OrcaBox-内网安装.exe 管理员模式)"]
        A1["添加仅内网可访问的团队内置 Skill / MCP"] --> A2["配置内网默认模型服务地址"]
        A2 --> A3["零编译追加固化为单文件分发版<br/>OrcaBox-内网安装.exe"]
    end

    subgraph IntranetUser["内网使用者"]
        U1["双击固化版 OrcaBox-内网安装.exe"] --> U2["自动识别/选择外网 .zip"]
        U2 --> U3{"本机是否已安装?"}
        U3 -- "首次安装" --> U4["填 API Key + 选盘(避开C盘)<br/>可选加个人 Skill/MCP"]
        U3 -- "已安装(更新)" --> U5["增量更新模式<br/>保留密钥与个人扩展 + 备份快照"]
        U4 --> U6["融合部署 + 适配配置 + 绑定 Orca"]
        U5 --> U6
        U6 --> U7["一键打开 Orca 图形工作台"]
    end

    O4 -. "物理介质 / 摆渡导入内网" .-> U2
    A3 -. "分发给内网使用者" .-> U1
```

### 3.3 跨平台单文件固化分发机制（零重新编译）

为了实现“管理员配好内置 Skill/MCP 后，一键生成单个可执行文件发给使用者”：
- 采用 **Binary Tail ZIP Overlay** 机制（Go 标准库 `archive/zip` 支持从可执行文件尾部定位 EOCD 读取附带的 ZIP 数据）：
  1. 管理员点击 **「生成分发版应用」**；
  2. 程序复制一份干净的自身二进制（剥离已有尾部 Overlay，防止重复叠加），将 `builtin.json`（含 `role: "user"` 锁定标记、团队扩展清单、本地文件与默认网关）以标准 ZIP 格式无损追加到新二进制末尾（耗时 < 1 秒，**无需安装 Go 编译器**）；
  3. **平台兼容细节**：
     - **Windows (PE `.exe`) & Linux (ELF)**：直接尾部追加即可执行，零额外步骤；
     - **macOS (Mach-O)**：尾部追加后会破坏原有签名，导出器自动保留可执行权限并在 macOS 宿主上执行 `codesign --force --sign -`（ad-hoc 重签）；若跨平台在 Windows/Linux 为 macOS 导出，则自动回落输出 `OrcaBox-Installer-macos.zip`（可执行文件 + 同级只读 `builtin.orcabox` 伴随文件），确保 macOS Gatekeeper 稳定运行。
  4. 使用者运行程序时，启动层按顺序自动探测「尾部 Overlay → 同级 `builtin.orcabox`」：
     - **检测到内置包** → 自动进入**使用者模式**（静默加载只读内置基线、不展示内置列表与管理员入口，保留个人扩展入口）；
     - **未检测到内置包**（或管理员显式传 `--admin` 参数）→ 进入**管理员配置模式**。

---

## 4. 整体工程架构

### 4.1 技术栈选型

| 层级 | 选型 | 说明 |
| :--- | :--- | :--- |
| **后端与核心引擎** | Go 1.24+ | 单文件交叉编译、`-ldflags="-s -w"` 压缩体积、原生 `archive/zip` / `net/http` / `embed` |
| **前端 UI** | 原生 ES Modules + CSS Design Tokens | 零框架、零 `node_modules` 膨胀，总计 < 45 KB，通过 `//go:embed` 直接打入单文件 |
| **前后端通信** | REST API + SSE (`EventSource`) | 实时推送下载、物化、打包、安装与更新进度和日志 |
| **桌面窗口形态** | Edge/Chrome `--app` 模式 + 窗口连接 | 无地址栏原生观感；无 Chromium 内核浏览器时自动降级系统默认浏览器 |
| **本地持久化** | 结构化 JSON + 本地托管资产目录 | 透明、易备份导出，不引入额外数据库依赖 |

### 4.2 工程目录结构

```text
OrcaBox/
├── .github/
│   └── workflows/
│       └── release.yml              # Tag / 手动触发：交叉编译 Win/macOS/Linux 双应用 + SHA256SUMS 发布
├── cmd/
│   ├── online-packer/main.go        # 外网打包端入口 -> OrcaBox-Packer
│   └── offline-installer/main.go    # 内网安装端入口 -> OrcaBox-Installer
├── internal/
│   ├── schema/
│   │   ├── manifest.go              # 离线包 manifest.json 契约定义（全量 / 增量更新）
│   │   ├── builtin.go               # 单文件固化内置包结构（builtin.json）
│   │   └── state.go                 # 本机安装状态（.orcabox-state.json）与持久化模型
│   ├── overlay/
│   │   └── bin_zip.go               # 跨平台 Binary Tail ZIP Overlay + 同级 builtin.orcabox 读取
│   ├── catalog/
│   │   ├── orca_sync.go             # 实时拉取解析 orca.dev supported.md / native-chat.md
│   │   └── recipes.go               # Agent 离线下载配方加载与 npm 兜底解析
│   ├── store/
│   │   └── store.go                 # 预设方案、内置/个人 Skill 与 MCP 持久化托管
│   ├── packer/
│   │   ├── cache.go                 # 外网大文件下载缓存（Orca / Node / uv 复用与清理）
│   │   ├── materialize_npm.go       # npm / npx 离线物化（预装完整 node_modules）
│   │   ├── materialize_py.go        # uvx / Python 离线 wheel 打包
│   │   └── zip_builder.go           # 流式生成全量/增量 ZIP + 全量 SHA-256 校验
│   ├── installer/
│   │   ├── disk_windows.go          # Windows 磁盘检测（默认自动避开 C 盘）
│   │   ├── disk_unix.go             # macOS / Linux 默认安装路径探测（~/OrcaBox）
│   │   ├── preflight.go             # 包校验、检测首次安装 vs 更新模式、版本比对
│   │   ├── backup.go                # 升级前原子快照备份与一键回滚
│   │   ├── deploy.go                # 解压运行时、静默装 Orca、部署 CLI 与 PATH
│   │   └── verify.go                # CLI 版本校验 + orca mcp list + JSON-RPC 握手自检
│   ├── bridge/
│   │   ├── orca_plugin.go           # 生成声明式 orca-plugin.json (contributes.mcpServers) 并安装
│   │   ├── skills_sync.go           # 统一部署 ~/.agents/skills/ 并按平台创建 Junction/Symlink
│   │   └── env_gateway.go           # 统一注入内网大模型网关与 API Key 环境变量
│   ├── sysui/
│   │   ├── browser.go               # 全平台拉起 Edge/Chrome --app 窗口及默认浏览器/headless 降级
│   │   ├── dialog_windows.go        # Windows 原生资源管理器选目录/文件/打开目录
│   │   ├── dialog_darwin.go         # macOS 原生 Finder (osascript) 选目录/文件/打开目录
│   │   └── dialog_linux.go          # Linux (zenity/kdialog) 选目录及无桌面降级
│   └── server/
│       ├── server.go                # 本地随机端口 HTTP Server + 窗口生命周期
│       ├── sse.go                   # SSE 任务进度与日志流管理
│       ├── handlers_online.go       # 外网打包端 API 路由
│       └── handlers_offline.go      # 内网安装端 API 路由
├── recipes/
│   └── agents.json                  # 热门 Agent 多平台离线抓取配方表
├── web/                             # Go embed 静态前端（零框架轻量模块化）
│   ├── index.html
│   ├── styles/
│   │   ├── tokens.css               # 设计变量（色板、圆角、阴影、字阶）
│   │   ├── base.css                 # 按钮、表单、开关、弹窗基础样式
│   │   └── views.css                # 打包页、安装窗、管理面板布局样式
│   └── js/
│       ├── main.js                  # 启动引导：读 /api/bootstrap 决定应用身份与角色
│       ├── api.js                   # REST 请求 + 窗口连接与重连
│       ├── store.js                 # 极简响应式状态容器
│       ├── ui/                      # icons.js / modal.js / toast.js
│       └── views/                   # online.js / offline.js / admin.js / progress.js
├── scripts/
│   └── build.go                     # 纯 Go 跨平台构建器（go run ./scripts/build.go，Win/Mac/Linux 通用）
├── Makefile                         # 标准构建与测试快捷命令（make build / make build-all / make test）
├── DESIGN.md                        # 本设计文档
├── demo.html                        # 定稿交互原型
└── go.mod
```

---

## 5. 前端架构与前后端 API 契约

### 5.1 前端模块化设计
- **单套前端，按启动身份渲染**：页面加载后调用 `GET /api/bootstrap`，由后端告知：
  - `appKind`: `"online-packer"` | `"offline-installer"`
  - `role`: `"admin"` | `"user"`（是否已通过 PE 尾部固化锁定为使用者模式）
  - `defaultInstallDir`: 后端探测出的最佳非系统盘路径（如 `D:\OrcaBox`）
  - `detectedState`: 若内网本机已安装，返回已装版本与组件清单（自动激活更新模式）
- **窗口生命周期**由每个页面独立的 SSE 连接维护。后台计时器暂停时，窗口连接仍能保持本地服务运行。断线时使用心跳和重连宽限期。`pagehide` 通知后，仅释放对应窗口。最后一个窗口正常关闭且无写入任务时，Go 进程约 2 秒后退出。

### 5.2 核心 API 清单

| 方法与路径 | 适用端 | 说明 |
| :--- | :--- | :--- |
| `GET /api/bootstrap` | 双端 | 返回应用类型、角色、已加载的内置摘要、推荐安装目录及本机已安装状态 |
| `GET /api/catalog` | 外网端 | 返回当前缓存的 Orca 支持 Agent 目录 |
| `POST /api/catalog/sync` | 外网端 | 实时拉取并解析 `orca.dev` 官网最新目录 |
| `GET/PUT /api/presets` | 管理员 | 读写持久化的预设方案列表 |
| `POST/DELETE /api/builtins` | 管理员 | 增删持久化内置 Skill / MCP（本地目录自动托管拷贝） |
| `POST /api/distribute` | 管理员 | 通过 PE Overlay 零编译生成单文件分发版 `.exe` |
| `POST/DELETE /api/user-extras` | 使用者 | 增删用户个人自定义 Skill / MCP（与内置基线隔离存储） |
| `POST /api/system/pick-folder` | 双端 | 调起原生资源管理器选择文件夹，返回完整绝对路径 |
| `POST /api/system/pick-zip` | 内网端 | 调起原生资源管理器选择外网带入的离线 `.zip` 包 |
| `POST /api/system/open-folder` | 双端 | 在资源管理器中打开输出目录或安装目录 |
| `POST /api/pack` | 外网端 | 异步发起全量/增量离线打包任务，返回 `taskId` |
| `POST /api/install` | 内网端 | 异步发起首次安装或增量更新任务，返回 `taskId` |
| `POST /api/rollback` | 内网端 | 从最近快照一键回滚到更新前版本 |
| `GET /api/tasks/{id}/events` | 双端 | **SSE 进度流**：推送 `{ percent, message, logLine, status, outputPath }` |

---

## 6. 核心数据契约与离线包结构

### 6.1 外网产出的离线 ZIP 结构

```text
OrcaBox-win-x64-20261229.zip
├── manifest.json                # 清单、包类型(full/update-agents/update-ext)、版本、SHA-256
├── runtimes/                    # [full 包含] portable node-v22 / uv
├── orca/                        # [full / update-agents 包含] Orca Desktop 离线安装包
├── agents/                      # [full / update-agents 包含] 各所选 Agent 离线载体
│   ├── claude-code/
│   ├── pi/
│   └── ...
├── skills/                      # [可选] 外网携带的 Skill 目录
├── mcps/                        # [可选] 已完成离线物化的 MCP 目录
├── rules/<ID>/AGENTS.md         # [可选] 团队规则
├── roles/<ID>/agent.md          # [可选] 自定义智能体职责
├── commands/<ID>/command.md     # [可选] 快捷指令模板
└── plugins/<ID>/                # [可选] orca-plugin.json 与插件资源
```

清单仍用 Deflate。打包器和 npm 缓存按文件选择压缩方式，已压缩的资源和官方安装程序直接存储，大于等于 256 KiB 的其他文件采用 Zstandard（ZIP 方法 93），其余文件使用 Deflate 或直接存储。已存在的缓存保留原有编码，组装离线包时直接复制压缩数据。分发版应用的压缩格式保持不变。

安装器先核对路径、文件类型、数量、大小上限和清单，再使用最多 8 个工作协程从同一个已打开的 ZIP 并行展开。每个协程单独持有缓冲区和哈希对象。相邻小文件成批处理，写盘同时验证 ZIP CRC 和清单中的 SHA-256。错误或取消时等待全部文件句柄关闭，成功后才进入发布流程。详见[编码策略](internal/bundlezip/codec.go)和[解压流程](internal/installer/extract.go)。

`extensions` 保存规则、角色、快捷指令和插件的元数据。正文和插件目录参与逐文件校验。[启动目录](recipes/orca-agents.json)为每种能力声明目标文件、平台覆盖和技能目录。启动变体可复用配置。安装器按[文档格式](recipes/extensions.json)生成原生文件或技能，按路径去重，与 ZIP 中的程序无关。只有内置目录能指定写入位置。已有同名文档先备份再整份替换，回滚时核对文件和备份的摘要。详见[团队扩展](docs/team-extensions.md)。

### 6.2 `manifest.json` 契约示例

```json
{
  "schemaVersion": "1.0",
  "packType": "full",
  "targetOS": "windows",
  "targetArch": "amd64",
  "createdAt": "2026-12-29T17:00:00+08:00",
  "orca": {
    "version": "1.4.324",
    "installerPath": "orca/Orca-Setup-1.4.324.exe",
    "sha256": "..."
  },
  "runtimes": {
    "node": { "version": "22.12.0", "path": "runtimes/node-win-x64.zip", "sha256": "..." },
    "uv":   { "version": "0.5.x",   "path": "runtimes/uv.exe",           "sha256": "..." }
  },
  "agents": [
    {
      "id": "claude-code",
      "name": "Claude Code",
      "version": "2.1.8",
      "adapter": "claude",
      "carrier": "npm_bundle",
      "path": "agents/claude-code/",
      "entry": "bin/claude.cmd",
      "sha256": "..."
    }
  ],
  "skills": [],
  "mcps": []
}
```

### 6.3 内网安装与更新目录

Windows 检测到已注册并验证签名的 Orca 后，沿用工作台位置。已有 OrcaBox 记录时复用原助手目录，首次接入时使用安装器用户数据目录下的 `tools`。这两种路径都无需另选安装位置。原位更新只在临时目录展开工作台安装程序。仅更新助手时仍校验工作台载荷，跳过该程序的落盘。

全新安装优先选择剩余空间最大的非系统固定盘，以下示例使用 `D:\OrcaBox`。

```text
D:\OrcaBox\
├── .orcabox-state.json          # 本机已安装组件版本、内置清单与个人扩展记录（用于智能更新检测）
├── desktop\                     # 本次全新安装的 Orca 工作台
├── orca\                        # 全新安装保留的工作台安装程序
├── runtimes\                    # 便携 Node.js / uv
├── bin\                         # 统一 Agent CLI 启动封装（加入 PATH）
├── agents\                      # 各 Agent 离线本体
├── skills\
│   ├── builtin\                 # 管理员内置 Skills（更新时增量同步）
│   └── user\                    # 用户个人 Skills（更新时严格保留，绝不覆盖）
├── mcps\
│   ├── builtin\                 # 管理员内置 MCPs
│   └── user\                    # 用户个人 MCPs
└── backups\
    └── 20261229-170500\         # 每次安装/更新前的配置文件与旧版快照，支持一键回滚
```

---

## 7. Orca 统一分发桥接与增量更新设计

### 7.1 MCP 零适配分发（基于 Orca 原生声明式插件）

内网安装器不再直接篡改每个 Agent 的私有配置文件，而是自动在 `<install_dir>\orca-mcp-plugin\` 生成标准 Orca v2 声明式插件：

```json
{
  "manifestVersion": 2,
  "execution": "declarative",
  "id": "orcabox-mcp-bundle",
  "name": "OrcaBox MCP Bundle",
  "version": "1.0.0",
  "engines": { "orca": ">=1.4.276" },
  "contributes": {
    "mcpServers": [
      {
        "name": "corp-wiki",
        "url": "https://wiki.intranet.local/mcp"
      },
      {
        "name": "local-files",
        "command": "D:/OrcaBox/runtimes/node/node.exe",
        "args": ["D:/OrcaBox/mcps/builtin/filesystem/dist/index.js"]
      }
    ]
  }
}
```

随后静默执行：
```bash
orca plugin system on
orca plugin install D:\OrcaBox\orca-mcp-plugin --approve
```
Orca 接管后，所有经由 Orca 启动的 Agent（无论底层是 JSON、TOML 还是 JSONC）均可自动使用这批 MCP；未来更新 MCP 只需重新生成插件并递增版本号，由 Orca 自动生效。

### 7.2 Skills 统一分发（共享目录 + 目录链接）

- 内置技能与个人技能分别托管在 `<install_dir>/skills/builtin/` 和 `<install_dir>/skills/user/`。
- 安装器先移除指向上一版托管目录的过期链接，再处理用户级文档，最后为本次技能建立 Windows 目录联接或 Unix 符号链接。目录依据助手能力选择，共享目录只处理一次。个人目录和其他来源的链接保留。
- 规则、角色和快捷指令的更新均要记录原件。无改动时继承原记录。回滚时仅恢复仍与部署摘要一致的文件。通过技能提供的角色和指令与正式技能重名时，优先正式技能。

### 7.3 增量更新与安全保护规则
1. **自动识别更新**：内网安装端启动时读取已存在的 `.orcabox-state.json`，自动切入「更新模式」并对比新旧版本。
2. **数据保护**：
   - API 密钥由内网用户本地输入或更新，共享离线 ZIP 不包含个人密钥。
   - 更新时默认**保留原有 API 密钥、原有网关设置、用户 `skills/user/` 与 `mcps/user/`**；
   - 变动的旧组件与状态快照在 `backups/<timestamp>/` 中保留，支持组件回滚。Windows 原位更新先核验并更新 Orca，再切换助手。外部工作台版本不属于组件回滚范围。额外的个人数据备份默认关闭，通过安装接口启用后若备份失败，停止升级。
3. **健康自检**：部署/更新完毕后，对每个已装 Agent 执行 `--version` 校验，调用 `orca mcp list --json` 核验 MCP 已成功纳管，并对本地 stdio MCP 发起轻量 JSON-RPC `initialize` 握手测试。

---

### 7.4 同步本机 Orca 与助手的模型服务

安装页对服务地址和密钥的连续输入合并保存。首次安装前，密钥保存在当前用户的凭据目录，安装器记录地址、模型和凭据引用。匹配服务地址的首次安装成功后，移除临时引用和临时密钥。

服务地址和密钥保存后，或用户点击「获取模型」时，服务端从指定网关读取完整的 `data[].id`，按原值去重，保留大小写、路径和版本后缀。只依据显式能力元数据排除非对话模型。用 `catalogReady` 区分未查询、成功取得空目录和刷新失败，已确认目录与默认项分开保存。列表只剩一个选项且此前没有默认项时可自动选中。地址或密钥更换时清除旧目录和默认项。切换模型无需联网。

安装或保存服务后，地址和密钥齐全时按[工作台目录](recipes/orca-agents.json)同步全部 Orca 启动项，实际程序安装范围由 ZIP 单独决定。仅连接当前用户所用工作台的本机管道或 Unix 套接字，核对进程身份与可执行文件后才发送请求。工作台离线时记录待同步，下次经 OrcaBox 打开时重试。启动过程中只对第一次读取设置的临时错误重试，每次重新读取本机连接信息。已运行时最多等 2 秒，新启动时最多等 20 秒。写入请求不自动重放。

Windows 重启和升级分别判断进程占用。重启只等待工作台主进程，排除[以同一程序运行的 CLI 脚本](https://github.com/stablyai/orca/blob/v1.4.327/native/windows-cli-launcher/src/main.rs#L55-L127)、内部服务和 Electron 子进程。用户确认后先正常关闭窗口，区分[隐藏到托盘](https://github.com/stablyai/orca/blob/v1.4.327/src/main/window/main-window/main-window-close-lifecycle.ts#L100-L162)与销毁窗口后仍在保存的情况。仅对确认前启动、身份明确且没有窗口或保存提示的残留工作台执行后台停止。若新实例已出现则保留它。原位升级依然检查整个安装目录的进程占用。

通过 [Orca 本机设置接口](https://github.com/stablyai/orca/blob/v1.4.326/src/main/runtime/rpc/methods/client-state/client-ui.ts)读取启动环境，保留其他变量，提交前复核原值。用 `settings.update` 一并更新地址和密钥，再用 [Orca 的持久化写入方法](https://github.com/stablyai/orca/blob/v1.4.326/src/main/runtime/client/settings/runtime-client-settings.ts#L181-L218)确认提交并读回核对。使用 [Orca 的启动选项](https://github.com/stablyai/orca/blob/v1.4.327/src/shared/agent-launch/choices/agent-launch-settings.ts)单独更新默认模型并核对结果，保留其他启动参数。需要提供方前缀或本地别名的助手，按声明式规则生成选择值，传给网关的模型 ID 保留原样。

安装器只采用[随程序编译的规则](recipes/gateways.json)确定助手个人配置的位置和要更新的字段。启动目录声明共享配置和不支持的原因，按原生配置去重。只按目录中的显式能力声明匹配额外协议。保存自定义服务或安装助手时，先检查每个助手的配置，再备份要修改的已有文件，逐项写入并核对结果。对每个受管理的目录字段记录内容摘要，后续整项替换，避免残留已下架的 ID。支持 JSON、JSONC、JSON5、TOML、YAML 和 `.env`。同时保存个人条目的列表按声明字段合并。只通过启动环境传入密钥且从本机文件读取地址的启动器会检查对应凭据的写入标记。取得非空目录后，安装或主动刷新可在备份后替换冲突的网关配置，无法合并时仅重建允许恢复的文件。仅切换模型时保留冲突项。独立账号需要会话目录时，使用不含密钥的模型文件并保留用户自定义参数。单个助手失败不阻止其余助手。[网关模型管理](docs/model-catalog.md)列出同步方式和限制。助手文件的写入结果与 Orca 启动设置的同步状态分别展示。凭据和配置文件内容不会返回页面或写入技术日志。

---

## 8. 跨平台抽象与 CI/CD 流水线设计

### 8.1 跨平台差异隔离矩阵（Go Build Tags）

所有平台相关逻辑严格隔离在带 `_windows.go` / `_darwin.go` / `_linux.go` 后缀的文件中，核心业务零平台判断污染：

| 能力 | Windows (`amd64`) | macOS (`arm64` / `amd64`) | Linux (`amd64` / `arm64`) |
| :--- | :--- | :--- | :--- |
| **原生目录/文件选择器** | Win32 / PowerShell STA `FolderBrowserDialog` | `osascript` (`choose folder` / `choose file`) | `zenity` / `kdialog`（无桌面自动降级手填路径） |
| **默认安装目录** | 自动扫描非 C 盘最大可用空间（如 `D:\OrcaBox`） | `~/OrcaBox` | `~/OrcaBox`（或 `/opt/orcabox`） |
| **应用窗口唤起** | Edge / Chrome `--app` → 降级 `explorer` | Chrome / Edge `--app` → 降级 `open` | Chrome / Chromium `--app` → 降级 `xdg-open` / `--headless` |
| **Skills 目录链接** | Directory Junction（免管理员权限） | `os.Symlink` | `os.Symlink` |
| **环境变量与 PATH** | 注册表 `HKCU\Environment` + `WM_SETTINGCHANGE` | 幂等写入 `~/.zshrc` / `~/.bash_profile` | 幂等写入 `~/.bashrc` / `~/.zshrc` / `~/.profile` |
| **单文件固化分发** | PE 尾部追加 ZIP Overlay | Mach-O 尾部追加 + ad-hoc 重签（跨平台导出回落伴随文件） | ELF 尾部追加 ZIP Overlay |

### 8.2 跨平台统一构建（废弃 Windows-only 脚本）

使用纯 Go 构建工具 `scripts/build.go`（配合 `Makefile`），在 Windows / macOS / Linux 上均可通过同一条命令交叉编译全部 5 个目标平台产物，**零 shell 脚本方言兼容问题**：

```bash
# 仅构建当前系统双应用
go run ./scripts/build.go

# 一键交叉编译全平台（windows/amd64, darwin/arm64, darwin/amd64, linux/amd64, linux/arm64）
go run ./scripts/build.go --all --version v0.1.0
```

编译参数统一启用 `CGO_ENABLED=0 -trimpath -ldflags="-s -w -X main.Version=..."`，确保纯静态无 libc 依赖、产物最小化。

### 8.3 发布流水线（仅保留轻量跨平台构建发布）

不引入繁琐的日常测试 CI 与定时任务，仅保留一个极简的 **`.github/workflows/release.yml`**（推送 `v*` Tag 或手动触发 `workflow_dispatch`）：
- 调用 `go run ./scripts/build.go --all --version <tag>` 交叉编译全平台（Windows `amd64`、macOS `arm64`/`amd64`、Linux `amd64`/`arm64`）的 `OrcaBox-Packer` 与 `OrcaBox-Installer` 静态单文件；
- 自动生成 `SHA256SUMS.txt` 校验清单并创建 Release 附带全部产物（后续如迁至内网 GitLab CI，等价命令直接复用同一句 `go run ./scripts/build.go --all` 即可）。

---

## 9. 分阶段实现路线图

| 阶段 | 交付目标 | 验收标准 |
| :--- | :--- | :--- |
| **Phase 1（核心闭环 MVP）** | 搭建跨平台 Go 双应用骨架（`online-packer` + `offline-installer`）+ `scripts/build.go` + `.github/workflows/release.yml` + 内嵌极简前端；内置完整 22 个主流 Agent 的 `recipes/agents.json`；实现 **Orca 官网动态同步**、**持久化 Store**、**单文件固化分发**、**全平台目录选择 & 智能选盘**、**Orca 声明式插件统一分发 MCP + `~/.agents/skills` 共享分发** | 一条命令编出 Win/Mac/Linux 双应用（各 < 10 MB）；双击秒开独立窗口；外网打包出真实 ZIP，内网完成首次安装与更新模式切换、自动通过 Orca 插件纳管 MCP |
| **Phase 2（离线物化与健壮性）** | 完善外网下载缓存复用与一键清理、`npm`/`npx`（覆盖全部 16 个 npm 类 Agent + JS MCP）与 `uvx` 自动化离线物化引擎、`github_release`/`installer_capture` 抓取器、SHA-256 校验、配置备份与一键回滚、MCP JSON-RPC 握手自检 | 纯断网机器实测：无需预装 Node/Python，解压离线包一次安装成功且离线 MCP 正常响应 |
| **Phase 3（多平台实机打磨）** | 补充 macOS / Linux 实机端到端验证、`recipes/agents.json` 远端热更新拉取、以及可选内网 `.gitlab-ci.yml` 模板 | 全平台一键打包、跨网离线安装与无损增量更新稳定闭环 |
