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

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./assets/pipeline.svg" />
    <source media="(prefers-color-scheme: light)" srcset="./assets/pipeline-light.svg" />
    <img src="./assets/pipeline-light.svg" alt="OrcaBox 工作流程：外网打包、跨网传入、内网离线部署" width="100%" />
  </picture>
</div>

## 为什么用 OrcaBox

- **开箱即用** — 双端单文件，无需前端或环境配置，离线包免手动解压。
- **跨平台打包** — 一台外网机即可打包 Windows、macOS、Linux（x64 / ARM64）。
- **内置 22 款助手** — 涵盖 Claude Code、Codex、OpenCode、Antigravity 等，按需勾选。
- **统一配网关** — 填写内网网关与密钥，获取模型并选择默认项。安装器会同步到工作台及支持的助手，修改原生配置前会先备份。
- **安全可回滚** — 逐文件 SHA-256 校验，升级前自动快照，随时一键回退。
- **团队一键分发** — 管理员可预置技能、MCP、团队规则、自定义智能体、快捷指令和 Orca 插件，导出隐藏管理入口的分发版。

## 3 步开始

1. 从 [Releases](https://github.com/ling-kong-ran/OrcaBox/releases) 下载对应系统的打包器与安装器（macOS / Linux 需 `chmod +x`）。
2. 在外网打开 `OrcaBox-Packer`，选择目标系统与助手，生成离线 ZIP。
3. 将 ZIP 和 `OrcaBox-Installer` 传入内网。打开安装器，点「浏览」选择离线 ZIP，或核对自动填入的文件名，再开始安装。离线包无需解压。

安装器的「新手引导」随时可以跳过或重看。已有安装记录时，更新助手或团队扩展仍需选包。只改服务配置可直接进入下一步。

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
go run ./scripts/build.go --all --version v0.1.2   # 构建全 5 平台产物至 dist/
go test ./...                                      # 运行离线测试
node --test web/tests/ui.test.mjs                  # 设置 CHROME 为浏览器可执行文件路径后可运行界面测试
```

---

[网关模型](docs/model-catalog.md) · [团队扩展](docs/team-extensions.md) · [Windows 内网安装](docs/windows-offline.md) · [接口说明](API.md) · [设计文档](DESIGN.md) · [隐私说明](docs/privacy.md) · [卸载指南](docs/uninstall.md) · [代码签名](docs/code-signing.md) · [MIT License](LICENSE)
