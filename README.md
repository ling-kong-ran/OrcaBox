<div align="center">

<img src="./assets/hero.svg" alt="OrcaBox" width="100%" />

<br />

[![Release](https://img.shields.io/github/v/release/ling-kong-ran/OrcaBox?style=for-the-badge&color=6366f1&labelColor=0f172a)](https://github.com/ling-kong-ran/OrcaBox/releases)
[![Platforms](https://img.shields.io/badge/Win_%C2%B7_macOS_%C2%B7_Linux-10b981?style=for-the-badge&labelColor=0f172a)](#3-步开始)
[![Agents](https://img.shields.io/badge/22_AI_Agents-a78bfa?style=for-the-badge&labelColor=0f172a)](#支持的-ai-助手)
[![License](https://img.shields.io/badge/MIT-38bdf8?style=for-the-badge&labelColor=0f172a)](LICENSE)

<p>
  <strong>让内网也能轻松用上 Orca 工作台与主流 AI 编程助手。</strong><br />
  外网打一个包，拷进内网，双击安装即用。
</p>

</div>

---

## 工作流程

```mermaid
flowchart LR
    subgraph online["外网电脑 · OrcaBox-Packer"]
        A["勾选 Orca + AI 助手"] --> B["附加团队技能与 MCP"]
        B --> C["导出目标平台 ZIP"]
    end

    C -. "U盘 / 网闸传入内网" .-> D

    subgraph offline["内网电脑 · OrcaBox-Installer"]
        D["拖入 ZIP · 自动校验"] --> E["离线安装 / 原位升级"]
        E --> F["配置内网模型网关"]
        F --> G["一键启动 Orca 工作台"]
    end
```

## 为什么用 OrcaBox

- **开箱即用** — 双端单文件，无需前端或环境配置，离线包免手动解压。
- **跨平台打包** — 一台外网机即可打包 Windows、macOS、Linux（x64 / ARM64）。
- **内置 22 款助手** — 涵盖 Claude Code、Codex、OpenCode、Antigravity 等，按需勾选。
- **统一配网关** — 填一次内网网关与密钥即可同步到工作台，省去逐个配置。
- **安全可回滚** — 逐文件 SHA-256 校验，升级前自动快照，随时一键回退。
- **团队一键分发** — 管理员可预置技能、MCP 与内网网关，导出隐藏管理入口的分发版。

## 3 步开始

1. 从 [Releases](https://github.com/ling-kong-ran/OrcaBox/releases) 下载对应系统的打包器与安装器（macOS / Linux 需 `chmod +x`）。
2. 在外网打开 `OrcaBox-Packer`，选择目标系统与助手，生成离线 ZIP。
3. 将 ZIP 和 `OrcaBox-Installer` 传入内网，双击安装器完成部署并启动 Orca。

> 离线包不包含模型权重，实际对话需配合内网模型网关或账号；请仅安装可信来源的包并勿分享本地启动链接。

## 支持的 AI 助手

完整配方见 [recipes/agents.json](recipes/agents.json)：

| 类型 | 助手列表 |
| :--- | :--- |
| **主推** | `Claude Code` · `Codex` · `Pi` · `OpenCode` · `Antigravity` · `DeepSeek Harness` |
| **更多图形聊天** | `Qwen Code` · `Kimi` · `MiniMax` · `Grok` · `Copilot` · `Droid` · `Kilo` · `OMP` · `Goose` · `Hermes` · `Muse` · `Cursor CLI` · `Kiro` |
| **终端助手** | `CodeBuddy` · `Qoder CLI` · `Cline CLI` |

## 从源码构建

```bash
go run ./cmd/online-packer                         # 启动外网打包器
go run ./cmd/offline-installer                     # 启动内网安装器
go run ./scripts/build.go --all --version v0.1.1   # 构建全 5 平台产物至 dist/
go test ./...                                      # 运行离线测试
```

---

[接口说明](API.md) · [设计文档](DESIGN.md) · [隐私说明](docs/privacy.md) · [卸载指南](docs/uninstall.md) · [代码签名](docs/code-signing.md) · [MIT License](LICENSE)
