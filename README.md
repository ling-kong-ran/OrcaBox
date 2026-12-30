<div align="center">

<img src="./assets/hero.svg" alt="OrcaBox — Air-Gapped Offline Packager &amp; Installer for Orca Workbench" width="100%" />

<br />

[![Releases](https://img.shields.io/badge/Releases-Download-6366f1?style=for-the-badge&labelColor=0f172a)](https://github.com/ling-kong-ran/OrcaBox/releases)
[![Go](https://img.shields.io/badge/Go-1.23%2B-38bdf8?style=for-the-badge&labelColor=0f172a)](go.mod)
[![Platforms](https://img.shields.io/badge/Platforms-Win_%C2%B7_macOS_%C2%B7_Linux-10b981?style=for-the-badge&labelColor=0f172a)](#快速上手)
[![Agents](https://img.shields.io/badge/Agents-22_Built--in_Recipes-a78bfa?style=for-the-badge&labelColor=0f172a)](#内置-22-款助手)

<p>
  <strong>外网一键打包，内网离线部署 Orca 工作台、AI 助手、技能与 MCP。</strong><br />
  双端单文件 · Go 原生零前端依赖 · 跨 5 平台 · SHA-256 校验 · 一键回滚
</p>

<p>
  <a href="#核心亮点"><b>亮点</b></a> ·
  <a href="#快速上手"><b>快速上手</b></a> ·
  <a href="#内置-22-款助手"><b>22 款助手</b></a> ·
  <a href="#网关与分发"><b>网关与分发</b></a> ·
  <a href="#构建与验证"><b>构建与验证</b></a>
</p>

</div>

---

## 核心亮点

- **双端离线交付** — 外网 `OrcaBox-Packer` 按目标平台生成离线 ZIP，内网 `OrcaBox-Installer` 解压时逐个校验文件（不含模型权重，需接入内网模型网关或账号）。
- **高速打包与断点续传** — 大文件支持 HTTP Range 续传与 4 段并行下载；npm 助手/MCP 共用缓存与 16 路并行拉取，禁用安装脚本，Python 使用预编译 Wheel。
- **统一网关，无侵入同步** — 通过 [Orca 启动设置](https://orca.dev/docs/settings)统一注入 OpenAI / Anthropic 自定义网关与密钥，支持 `GET /models` 连通测试，**不改写**各助手个人配置。
- **原位升级与一键回滚** — 逐载荷核对 SHA-256；Windows 自动验签原位升级已有 Orca 并保留数据；更新前自动打组件快照，随时回滚。
- **团队分发版固化** — 管理员可预置团队 `SKILL.md` 技能、MCP 与内网网关，导出隐藏管理员入口的**分发版应用**（绝不夹带个人密钥）。

<div align="center">
  <img src="./assets/pipeline.svg" alt="OrcaBox Air-Gapped Delivery Pipeline" width="100%" />
</div>

---

## 快速上手

从 [Releases](https://github.com/ling-kong-ran/OrcaBox/releases) 下载对应平台程序（`windows-amd64.exe` / `darwin-arm64` / `darwin-amd64` / `linux-arm64` / `linux-amd64`，Unix 需 `chmod +x`）：

1. **外网打包**：打开 `OrcaBox-Packer`，勾选所需 AI 助手、技能与 MCP，按**内网目标系统/架构**生成离线 ZIP（默认输出至 `Downloads/OrcaBox`）。
2. **传入内网**：将 `OrcaBox-*.zip` 与对应平台的 `OrcaBox-Installer` 一起传入内网（无需手动解压）。
3. **离线安装**：打开 `OrcaBox-Installer`（自动识别同目录 ZIP，支持拖放），按需填写内网模型网关与密钥，完成后点击「打开 Orca 工作台」即可（日后可用 `bin/OrcaBox-Start` 启动）。

如果 Windows 升级提示 Orca 仍被占用，请按提示退出相应窗口或终端，再点「已退出，继续安装」。在原任务中可保留已完成的校验和解压结果，每次最多等待 30 分钟。

> **安全提示** 请勿分享本地浏览器中带会话凭据的地址。跨网传包请通过可信渠道核对整包 SHA-256 摘要，仅安装可信来源的包与扩展。

[Code signing policy](docs/code-signing.md) · [隐私说明](docs/privacy.md) · [卸载指南](docs/uninstall.md) · [MIT 许可证](LICENSE)

---

## 内置 22 款助手

打包器自动同步 [Orca 支持目录](https://orca.dev/docs/agents/supported.md) 并按平台筛选，动态配套 **Node 24 LTS**（完整配方见 [recipes/agents.json](recipes/agents.json)）：

| 类别 | 内置助手 |
| :--- | :--- |
| **主推（图形聊天）** | `Claude Code` · `Codex` · `Pi` · `OpenCode` · `Antigravity` · `DeepSeek Harness` |
| **更多图形聊天** | `Qwen Code` · `Kimi` · `MiniMax Code` · `Grok` · `Copilot` · `Droid` · `Kilo` · `OMP` · `Goose` · `Hermes` · `Muse Code` |
| **macOS / Linux** | `Cursor CLI` · `Kiro` |
| **终端助手** | `CodeBuddy` · `Qoder CLI` · `Cline CLI` |

---

## 网关与分发

- **3 种离线包**：`完整离线安装包`（首次部署）、`助手更新包`（升级工作台与助手）、`扩展更新包`（增量更新技能/MCP）。
- **网关自动适配**：填 `https://gw.example.com/team/v1` 时，OpenAI 兼容助手保留 `/team/v1`，Claude 自动取 `/team` 并启用宿主路由；仅填密钥则走原生 API Key。
- **凭据边界**：密钥独立存于当前用户受权限保护的 `OrcaBox/credentials`（未加密）并同步至本机 Orca 启动环境，请在可信机器与项目中使用。
- **后台保活**：打包与安装均可最小化运行，断连后保留 30 分钟重连窗口。

---

## 构建与验证

需要 **Go 1.23+**，无需安装任何前端依赖：

```bash
# 运行两端
go run ./cmd/online-packer
go run ./cmd/offline-installer

# 构建 5 平台发行包（产物及 SHA256SUMS.txt 输出至 dist/）
go run ./scripts/build.go --all --version v0.1.1

# 本地离线测试
go test ./... && go vet ./... && node --test web/tests/ui.test.mjs
```

<details>
<summary><b>启动参数与进阶测试</b></summary>

| 参数 | 说明 |
| :--- | :--- |
| `--headless` | 不拉起浏览器，仅保持后台服务 |
| `--url-file <path>` | 将带会话凭据的本地地址写入新文件，退出时删除 |
| `--data-dir <dir>` | 指定配置、缓存与默认工具目录 |
| `--admin` | 忽略分发版固化配置，以原始管理员模式启动 |
| `--recipes-url <https>` | 仅打包端：指定受信任的自定义配方源 |

完整离线包校验测试（PowerShell）
```powershell
$env:ORCABOX_FULL_ZIP = (Get-ChildItem .\packages\*full*.zip | Select-Object -First 1).FullName
go test -v -count=1 ./integration
```

</details>

---

**相关文档**：[接口说明 (API.md)](API.md) · [设计文档 (DESIGN.md)](DESIGN.md) · [助手配方](recipes/agents.json) · [发布工作流](.github/workflows/release.yml)
