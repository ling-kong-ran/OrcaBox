# OrcaBox 隐私说明 · Privacy notice

本说明适用于 OrcaBox 外网打包器、内网安装器和本机启动器。OrcaBox 无需注册账号，当前代码没有向项目维护者上报使用统计、崩溃日志、项目内容或密钥的功能。**打包器启动时可能联网**。安装器使用本地离线包，但所安装的 Orca、助手和扩展有各自的网络行为。

## 何时联网

| 触发条件 | 接收方和数据 |
| --- | --- |
| 打开打包器或手动刷新目录 | 本地缓存缺失或超过 24 小时时，打包器在后台从 `orca.dev` 读取助手目录和图形聊天支持表。指定 `--recipes-url` 时还会读取该 HTTPS 团队配方源。手动刷新会跳过时效检查。 |
| 生成离线包 | 按所选组件和缓存情况，从 [GitHub](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement)（`github.com`、`api.github.com`）、[npm](https://docs.npmjs.com/policies/privacy/)（`registry.npmjs.org`）、[PyPI](https://policies.python.org/pypi.org/Privacy-Notice/)（`pypi.org`）、[Node.js / OpenJS](https://openjsf.org/privacy)（`nodejs.org`）及其下载服务获取版本、依赖和文件。请求可体现包名、版本和平台，包括自定义包名。 |
| 选择厂商直接分发的助手 | 版本清单或安装文件来自 [Google Antigravity](https://antigravity.google/privacy/)（Google Cloud Run 和 `storage.googleapis.com`）、[Cursor](https://cursor.com/en-US/privacy)（`cursor.com`、`downloads.cursor.com`）、[Kiro](https://kiro.dev/docs/privacy-and-security/data-protection/)（`prod.download.cli.kiro.dev`）或 [Meta Muse](https://www.meta.com/help/superintelligence/1047255454427887/)（`api.meta.ai`、`lookaside.facebook.com`）。 |
| 在安装器点击「测试连接」 | 向填写的网关发送带 `Authorization: Bearer` 密钥的 `GET /v1/models`，保留网关的路径前缀。该操作不跟随重定向，不发送提示词。服务地址允许 HTTP，明文连接可能暴露密钥，请优先使用可信 HTTPS 服务。 |

下载服务、内容分发网络和配置的代理可能看到 IP 地址、请求时间、客户端信息和请求的资源。以上链接指向相应服务的隐私或数据处理说明。安装器不会为补齐缺失组件自动访问公共包仓库。

## 本机数据和访问权限

- **浏览器界面。** 程序只监听 `127.0.0.1` 的随机端口。启动链接含本次访问凭据，浏览器使用会话存储和 Cookie。请勿分享启动链接、`--url-file` 文件、终端输出或含敏感信息的截图。窗口保活和进度事件发往本机。最小化后任务可继续，断线后通常保留前台 90 秒、后台 30 分钟的重连时间。最后一个窗口正常关闭后，程序等待写入完成再退出。无窗口模式需手动停止。
- **配置和缓存。** 本机保存所选路径、预设、配方、扩展副本、下载缓存和未完成任务。安装目录保存组件、启动脚本、服务地址、凭据引用、安装记录及更新快照。Windows 安装器会核对本机注册记录、程序签名和运行状态。若升级时启用了额外备份，备份可能含 Orca 历史、设置和凭据，请按敏感文件保管。
- **密钥。** 地址和密钥填全后，安装器可能在点击安装前就自动保存到本机。未完成首次安装时会保留待用凭据，成功后清理对应的待用副本。密钥文件存于当前用户的 `OrcaBox/credentials`，受 Windows 用户访问控制或 Unix `0600` 权限保护，**没有额外加密**。更换地址时不会自动把已保存的密钥发往不同的网关。清空输入框不会撤销旧密钥。
- **Orca 与助手。** 已部署助手后，OrcaBox 通过本机命名管道或 Unix 套接字读取 Orca 当前配置的助手启动环境，并尝试同步所选助手的网关和密钥，必要时在打开工作台后重试。Orca 可能独立保存这些值。由启动器打开的进程和继承其环境的子进程也可能读取它们。请只在可信环境中使用，并核对实际服务地址。助手可能使用自身账号或默认服务。

## 扩展、传包与第三方

导入本地技能或 MCP 时会复制所选目录中的文件。**完整离线包和扩展更新包会同时带入打包器中的团队及个人扩展**，包括工具参数、HTTP MCP 地址和本地文件。管理员生成的分发版应用只携带选中的团队方案与相关配置，不自动携带个人扩展或服务密钥。请先移除扩展文件、参数和地址中手工写入的口令、令牌或私有数据。输出文件由你决定是否传给他人。

安装或回滚时可能启动 Orca、注册本地插件、执行助手版本检查和本地 MCP 握手。检查用临时目录和受限环境，未对这些程序做网络隔离。OrcaBox 的本地检查会跳过 HTTP MCP。后续 Orca、助手、模型提供方和 MCP 可按其设置处理提示词、文件、工具输入输出或账号数据。参见 [Orca 隐私政策](https://orca.dev/privacy)和[遥测控制](https://orca.dev/docs/telemetry)，另请核对所选服务及组织的政策。

如果 Windows 发布程序带有有效数字签名，该签名仅适用于相应 EXE。随附的 `builtin.orcabox`、分发 ZIP、离线包、配置和扩展不因此获得发布者背书。请核对交付来源及通过可信渠道取得的摘要。

本机缓存可在打包器中清理。配置、密钥、历史副本和输出文件可能保留到手动删除。各平台位置、解除绑定及删除方法见[卸载说明](uninstall.md)。删除本机副本无法撤回已交付的文件或清除第三方记录。

## English summary

OrcaBox has no project-operated analytics or crash reporting. Its web UI listens on loopback. The packer automatically refreshes stale catalogs and downloads selected dependencies from third parties. The installer can save credentials locally before installation. Keys are access-restricted but unencrypted and may also persist in Orca's agent settings. The explicit connection test sends a bearer key to the chosen gateway. Installed tools may communicate independently. Review extensions before sharing bundles. See [uninstallation](uninstall.md) for data removal.
