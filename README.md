<div align="center">

<img src="./assets/hero.svg" alt="OrcaBox — Air-Gapped Offline Packager &amp; Installer for Orca Workbench" width="100%"/>

<br/>

[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?style=for-the-badge&logo=go&logoColor=white)](go.mod)
[![Platforms](https://img.shields.io/badge/Platforms-Win%20%C2%B7%20macOS%20%C2%B7%20Linux-4F46E5?style=for-the-badge)](#5-步快速上手)
[![Agents](https://img.shields.io/badge/Built--in%20Recipes-22%20AI%20Agents-10B981?style=for-the-badge)](#内置-22-款-ai-助手配方)
[![Frontend](https://img.shields.io/badge/Web%20UI-Zero%20Build%20Deps-18181B?style=for-the-badge)](#从源码构建与验证)
[![Security](https://img.shields.io/badge/Integrity-SHA--256%20Verified-047857?style=for-the-badge)](#信任与数据边界)

<p>
  <a href="#核心能力">核心能力</a> ·
  <a href="#跨网工作流">跨网工作流</a> ·
  <a href="#5-步快速上手">快速上手</a> ·
  <a href="#内置-22-款-ai-助手配方">22 款助手</a> ·
  <a href="#模型服务与统一网关">模型网关</a> ·
  <a href="#团队分发更新与回滚">团队分发与回滚</a> ·
  <a href="#从源码构建与验证">构建与验证</a>
</p>

</div>

---

**OrcaBox** 是一套面向内网与物理隔离环境的本地双端工具（`OrcaBox-Packer` + `OrcaBox-Installer`），用两个独立单文件应用把 **Orca 工作台、22 款 AI 编程助手、团队技能 (`SKILL.md`) 与 MCP 工具**安全打包并离线部署到 Windows、macOS 与 Linux。

> [!NOTE]
> 打包电脑需要连接外网；安装电脑可完全离线完成展开、验签与配置。离线包**不包含模型权重**，实际对话仍需内网/目标环境可用的模型服务或账号。

---

## 核心能力

| 能力维度 | 设计亮点 |
| --- | --- |
| **双端单文件 · 零前端依赖** | Go 1.23+ 原生编译，内嵌原生 JS 界面，浏览器本地呈现（优先 Edge / Chrome），后台最小化支持 30 分钟重连保活 |
| **5 平台交叉打包** | 一台外网机即可面向 `windows-amd64`、`darwin-arm64`、`darwin-amd64`、`linux-arm64`、`linux-amd64` 生成离线包 |
| **高速下载 & 断点续传** | 支持 HTTP Range 续传与最多 **4 段并行分块**；npm 助手/MCP 共用缓存与最多 **16 路并行拉取**，禁用安装脚本，Python 走预编译 Wheel |
| **统一模型网关同步** | 通过 [Orca 智能体启动设置](https://orca.dev/docs/settings) 统一注入 OpenAI / Anthropic 自定义网关与密钥，**不改写**各助手个人 JSON/TOML/登录记录 |
| **原位升级 & 一键回滚** | 逐载荷核对 SHA-256；Windows 自动验签原位升级已有 Orca 并保留数据；更新前自动打组件快照，支持一键回滚 |
| **团队分发版固化** | 管理员可预置团队技能、MCP 工具与默认内网网关，一键生成**分发版应用**并隐藏管理员入口（绝不夹带个人密钥） |

---

## 跨网工作流

<div align="center">
  <img src="./assets/pipeline.svg" alt="OrcaBox Online Packaging to Air-Gapped Offline Deployment Pipeline" width="100%"/>
</div>

---

## 5 步快速上手

1. **外网选择组件**：打开 `OrcaBox-Packer`，勾选需要的 AI 助手、技能与 MCP；展开「打包选项」按**内网目标电脑**选择系统、架构与输出目录（默认 `Downloads/OrcaBox`，首次部署保留「完整离线安装包」）。
2. **生成离线包**：点击「生成离线安装包」。网络中断或意外退出后，在同一用户下重开打包器点「继续下载」即可断点续传，也可展开技术日志查看实时传输量与依赖进度。
3. **跨网传入内网**：将生成的 `OrcaBox-*.zip` 与匹配目标平台的 `OrcaBox-Installer` 一并传入内网（无需手动解压）。安装器会自动预选同目录唯一的 ZIP，也支持拖放或手动选择。
4. **验签展开与配置**：核对组件版本与来源；Windows 检测到签名可信的已有 Orca 时直接复用，否则优先推荐剩余空间最大的非系统固定盘（macOS / Linux 默认 `~/OrcaBox`）。按需填写内网模型网关与密钥。
5. **一键启动工作台**：安装器自动装好 Orca CLI 与内置离线技能，并将新对话默认设为图形聊天。点击「打开 Orca 工作台」即可使用；日后可直接运行安装目录下的 `bin/OrcaBox-Start.exe`（macOS / Linux 为 `bin/OrcaBox-Start`）。

| 目标系统与架构 | 对应可执行文件名 | 备注 |
| --- | --- | --- |
| Windows x64 | `*-windows-amd64.exe` | 优先检测已有签名可信 Orca，否则推荐最大剩余空间非系统盘 |
| macOS Apple Silicon | `*-darwin-arm64` | 传输后若丢失执行位请先执行 `chmod +x` |
| macOS Intel | `*-darwin-amd64` | 传输后若丢失执行位请先执行 `chmod +x` |
| Linux ARM64 / x64 | `*-linux-arm64` / `*-linux-amd64` | 传输后若丢失执行位请先执行 `chmod +x` |

> [!CAUTION]
> 启动器以本机浏览器打开带会话凭据的本地地址，**请勿将该本地链接分享给他人**。

---

## 内置 22 款 AI 助手配方

打包器自动同步 [Orca 支持目录](https://orca.dev/docs/agents/supported.md) 与 [图形对话说明](https://orca.dev/docs/agents/native-chat.md)（缓存 24 小时，断网沿用本地目录），并按目标平台自动筛选，运行环境动态匹配 **Node 24 LTS**。

| 类别 | 内置配方（详见 [recipes/agents.json](recipes/agents.json)） |
| --- | --- |
| **精选主推（支持图形聊天）** | `Claude Code` · `Codex` · `Pi` · `OpenCode` · `Antigravity (agy)` · `DeepSeek Harness (dsh)` |
| **更多图形聊天助手** | `Qwen Code` · `Kimi Code CLI` · `MiniMax Code` · `Grok` · `GitHub Copilot CLI` · `Droid` · `Kilo Code CLI` · `OMP` · `Goose` · `Hermes` · `Muse Code` |
| **macOS / Linux 专属** | `Cursor CLI` · `Kiro` |
| **终端助手** | `CodeBuddy` · `Qoder CLI` · `Cline CLI` |

---

## 模型服务与统一网关

在安装器展开「**Orca 服务配置**」即可配置内网网关与 API 密钥（停止输入约 1 秒自动保存，按回车立即保存，无需选择 ZIP 或测试连接）：

- **路径自动适配**：支持带前缀网关（例如 `https://gw.example.com/team/v1`）。同步时 OpenAI 兼容助手保留 `/team/v1`，Claude 自动使用 `/team`（由客户端拼出 `/team/v1/messages`）。
- **认证模式**：同时填写网关与密钥时，使用 Bearer 凭据并自动启用 Claude 的[宿主路由设置](https://code.claude.com/docs/en/env-vars#claude-code-provider-managed-by-host)；仅填密钥不填网关时使用原生 API Key。
- **最小化连通测试**：仅在主动点击「测试连接」时携带 Bearer 凭据请求 `GET /team/v1/models`（不发送对话内容、不跟随重定向）；即使网关关闭了模型列表接口也可正常保存。
- **无侵入同步**：仅更新本次部署受管助手的 Orca 启动环境，保留自定义命令、参数与其他助手；**绝不改写**个人 JSON、TOML 或登录记录。

<details>
<summary>展开查看：同步生效说明、平滑重启与常见排查</summary>

- **配置生命周期**：首次安装前暂存于当前用户的安装器中，安装完成后转为正式配置；已安装机器可单独替换密钥，更改网关或路由前缀需重填密钥；仅更新软件时留空凭据即可沿用旧值。
- **生效方式**：若 Orca 正在运行，安装器尝试直接同步；否则从安装器点「打开 Orca」或运行 `OrcaBox-Start` 完成同步。显示「已同步到 Orca」后**新建**图形聊天或终端即生效（已有会话沿用启动时环境）。
- **安全重启**：仅针对本次安装对应的 Orca，最多等待 30 秒正常退出，超时不会强杀进程；若驻留托盘或 Linux 桌面不支持自动关闭，请从 Orca 菜单手动退出后重试。
- **测试通但聊天无请求？** 请检查 Orca「智能体」单助手环境覆盖、账号选择、模型名与网关协议权限。只接受 `x-api-key` 的自定义 Anthropic 网关或忽略标准环境变量的助手，仍需在服务端或 Orca 内单独适配。

</details>

---

## 团队分发、更新与回滚

### 3 种离线包类型

| 包类型 | 包含内容 | 适用场景 |
| --- | --- | --- |
| **完整离线安装包** | Orca 工作台 + 所选助手 + 运行环境 + 技能/MCP | 首次空白机器部署，或接入已有 Windows Orca |
| **助手更新包** | Orca 工作台 + 所选助手 + 所需运行环境 | 增量升级工作台与助手（已有 Windows Orca 也可直接首次接入） |
| **扩展更新包** | 指定技能 / MCP 扩展 + 必要运行环境 | 轻量推送团队技能与工具（需已有 OrcaBox 安装记录） |

### 管理员预置与分发版构建

原始应用内置「**管理员配置**」：外网端可预置团队 `SKILL.md` 技能与待打包工具，内网端可预置内网 MCP 与默认模型网关。点击「**生成分发版应用**」即可导出固化配置并隐藏管理员入口的分发版（个人扩展与密钥绝不写入）：
- **Windows / Linux**：直接生成单文件可执行程序。
- **macOS**：尝试本地临时签名并校验；若无法保留内置配置，自动输出原程序 + 同级 `builtin.orcabox` 的 ZIP（需一并解压）。

<details>
<summary>展开查看：技能/MCP 规则、Windows 原位升级、可选数据备份与一键回滚详情</summary>

- **技能与 MCP 扩展**：
  - 技能选择包含 `SKILL.md` 的目录（导入时复制内容，源文件修改需重导；勿含密钥、隐私或符号链接）。
  - MCP 支持目标机可达的 HTTP 服务、自带依赖的本地目录（填相对入口），外网端额外支持 npm / Python 包名；纯内网新增 Python 工具复用随包部署的 Python 运行时。
- **Windows 原位升级与共存**：
  - 检测到本机已注册且签名可信的旧版 Orca 时，验签通过后按原路径与用户范围原位升级，保留工作台数据；版本相同或更旧时保留本机 Orca，绝不装第二份。
  - 首次接入已有 Windows Orca 时，助手 CLI 与运行时默认落在 `%APPDATA%\OrcaBox\offline-installer\tools`（分发版为 `offline-installer\user\tools`），启动时优先使用并保留原有全局命令。
- **组件快照与一键回滚**：
  - 更新前自动备份受变动组件（快照不含密钥原文）；关闭正在使用的助手后点「回滚」即可恢复上一快照，当前网关与新密钥保持不变。
  - 需额外备份 Orca 个人资料时，可通过安装接口开启，将 `%APPDATA%\Orca` 与 `%USERPROFILE%\.orca` 备份至 `%LOCALAPPDATA%\OrcaBox\orca-backups`（含 `backup.json`，不含缓存与工作树；备份/校验失败则中止升级）。
- **断点恢复与缓存管理**：
  - 「放弃记录」仅清除续传提示；「清理缓存」会移除下载断点、缓存包与已整理依赖。
  - 打包器对支持 Range 的大文件最多 4 段并行写入，仅落盘连续已校验字节；遇到无法安全重建的 npm 依赖树会自动回退常规安装。

</details>

---

## 信任与数据边界

> [!IMPORTANT]
> 离线包内每个载荷文件展开时都会核对 **SHA-256**（防止文件损坏），但清单本身不证明发布者身份——发行版应用请对照 `SHA256SUMS.txt` 校验，跨网传输离线 ZIP 包请务必通过可信渠道核对整包 SHA-256 摘要，并只安装来源可信的扩展。

- **状态与配置**：配置与托管扩展存于用户配置目录的 `OrcaBox/`，安装状态记录在安装目录 `.orcabox-state.json`。
- **凭据隔离**：密钥独立保存在 Windows `%LOCALAPPDATA%\OrcaBox\credentials` 或 Unix 用户配置目录 `OrcaBox/credentials`（依赖当前用户 OS 文件权限保护，未加密）；同步后也会写入本机 Orca 启动环境，请在可信机器与可信项目中使用，勿将个人密钥放入共享技能或分发方案。
- **分发版角色边界**：隐藏管理员入口用于降低团队成员操作复杂度，不能替代操作系统权限隔离。

---

## 从源码构建与验证

### 本地构建（需 Go 1.23+，零前端依赖）

```bash
# 直接运行两端
go run ./cmd/online-packer
go run ./cmd/offline-installer

# 构建本机或全 5 平台发行产物（输出至 dist/ 与 SHA256SUMS.txt）
go run ./scripts/build.go
go run ./scripts/build.go --all --version v0.1.7
```

推送 `v*` 标签或手动触发 [Release 工作流](.github/workflows/release.yml) 即可自动构建并发布 5 平台校验文件。

### 启动参数

| 参数 | 说明 |
| --- | --- |
| `--headless` | 不自动打开浏览器，保持本地服务运行（Windows 图形程序建议配合 `--url-file`） |
| `--url-file <path>` | 将带会话凭据的本地启动地址写入新文件，正常退出时自动清理 |
| `--data-dir <dir>` | 指定配置与缓存目录（首次接入本机 Orca 时同时决定助手默认存放位置，不迁移已有安装/密钥） |
| `--admin` | 忽略固化分发配置，以原始管理员模式启动 |
| `--recipes-url <https>` | 仅打包端：指定可信团队配方源，格式参见 [recipes/agents.json](recipes/agents.json) |

### 测试与集成验证

```bash
# 单元、静态检查、竞态检测与前端测试（均无需联网）
go test ./...
go vet ./...
go test -race ./...
node --test web/tests/ui.test.mjs
```

<details>
<summary>展开查看：浏览器测试、完整包离线验签与本地网关实测</summary>

- **启用浏览器端到端测试**：将环境变量 `CHROME` 指向本机 Chromium 或 Edge 可执行文件路径。
- **离线验证完整包（不启动包内任何软件）**：
  ```powershell
  $env:ORCABOX_FULL_ZIP = (Get-ChildItem .\packages\*full*.zip | Select-Object -First 1).FullName
  go test -v -count=1 ./integration
  ```
- **可选实测环境变量**：
  - `ORCABOX_LIVE=1`：实测在线目录同步
  - `ORCABOX_TEST_ORCA`：指定本机 Orca CLI 路径执行只读插件检查
  - `ORCABOX_TEST_CLAUDE`：指定可信 Claude CLI 绝对路径，运行 `go test -count=1 -run TestLocalClaudeGateway ./internal/bridge` 验证本机回环流式网关

</details>

---

## 相关文档

- [接口说明 (API.md)](API.md)
- [架构与设计文档 (DESIGN.md)](DESIGN.md)
- [内置助手配方清单 (recipes/agents.json)](recipes/agents.json)
- [多平台发布工作流 (.github/workflows/release.yml)](.github/workflows/release.yml)
