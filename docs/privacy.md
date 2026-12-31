# OrcaBox 隐私说明 · Privacy notice

本说明适用于 OrcaBox 外网打包器、内网安装器和本机启动器。OrcaBox 无需注册账号，当前代码没有向项目维护者上报使用统计、崩溃日志、项目内容或密钥的功能。**打包器启动时可能联网**。安装器使用本地离线包，但所安装的 Orca、助手和扩展有各自的网络行为。

## 何时联网

| 触发条件 | 接收方和数据 |
| --- | --- |
| 打开打包器或手动刷新目录 | 本地缓存缺失或超过 24 小时时，打包器在后台从 `orca.dev` 读取助手目录和图形聊天支持表。指定 `--recipes-url` 时还会读取该 HTTPS 团队配方源。手动刷新会跳过时效检查。 |
| 生成离线包 | 按所选组件和缓存情况，从 [GitHub](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement)（`github.com`、`api.github.com`）、[npm](https://docs.npmjs.com/policies/privacy/)（`registry.npmjs.org`）、[PyPI](https://policies.python.org/pypi.org/Privacy-Notice/)（`pypi.org`）、[Node.js / OpenJS](https://openjsf.org/privacy)（`nodejs.org`）及其下载服务获取版本、依赖和文件。请求可体现包名、版本和平台，包括自定义包名。 |
| 选择厂商直接分发的助手 | 版本清单或安装文件来自 [Google Antigravity](https://antigravity.google/privacy/)（Google Cloud Run 和 `storage.googleapis.com`）、[Cursor](https://cursor.com/en-US/privacy)（`cursor.com`、`downloads.cursor.com`）、[Kiro](https://kiro.dev/docs/privacy-and-security/data-protection/)（`prod.download.cli.kiro.dev`）或 [Meta Muse](https://www.meta.com/help/superintelligence/1047255454427887/)（`api.meta.ai`、`lookaside.facebook.com`）。 |
| 在安装器填好网关地址与密钥，按回车、离开输入区、直接安装或打开工作台，或点击「获取模型」 | 向填写的网关发送带 `Authorization: Bearer` 密钥的 `GET /v1/models`，保留网关的路径前缀。分页只向同一地址继续请求。该操作不跟随重定向，不发送提示词。服务地址允许 HTTP，明文连接可能暴露密钥，请优先使用可信 HTTPS 服务。 |

下载服务、内容分发网络和配置的代理可能看到 IP 地址、请求时间、客户端信息和请求的资源。以上链接指向相应服务的隐私或数据处理说明。安装器不会为补齐缺失组件自动访问公共包仓库。

## 本机数据和访问权限

- **Windows 重启。** 安装器和启动器会在本机核对 Orca 的签名、完整路径、登录用户、会话、进程启动时间和窗口状态。仅在核对路径和登录身份后读取对应程序的启动参数，用来区分工作台、终端服务和其他子进程。参数不写入日志或发送给外部服务。确认重启后若工作台未正常退出，程序可能结束已无可见窗口或保存提示的工作台主进程，未保存的内容可能丢失。
- **Windows 升级。** 安装器在本机检查 Orca 的注册路径、进程所属账户、登录会话、启动时间及窗口状态。确认退出并更新后，安装器先请求正常退出。若仅剩已确认的后台进程占用更新文件，安装器可能强制结束这些进程，未保存的工作可能丢失。安装器不会把进程清单发送到外部服务。

- **浏览器界面。** 程序只监听 `127.0.0.1` 的随机端口。启动链接含本次访问凭据，浏览器使用会话存储和 Cookie。请勿分享启动链接、`--url-file` 文件、终端输出或含敏感信息的截图。窗口保活和进度事件发往本机。最小化后任务可继续，断线后通常保留前台 90 秒、后台 30 分钟的重连时间。最后一个窗口正常关闭后，程序等待写入完成再退出。无窗口模式需手动停止。
- **配置和缓存。** 本机保存所选路径、预设、配方、扩展副本、下载缓存和未完成任务。安装目录保存组件、启动脚本、服务地址、凭据引用、模型 ID 列表、默认选择、安装记录及更新快照。旧快照也可能包含内网模型名称。Windows 安装器会核对本机注册记录、程序签名和运行状态。若升级时启用了额外备份，备份可能含 Orca 历史、设置和凭据，请按敏感文件保管。
- **密钥。** 地址和密钥填全后，安装器可能在点击安装前就自动保存到本机。未完成首次安装时会保留待用凭据，成功后清理对应的待用副本。密钥文件存于当前用户的 `OrcaBox/credentials`，受 Windows 用户访问控制或 Unix `0600` 权限保护，**没有额外加密**。更换地址时不会自动把已保存的密钥发往不同的网关。清空输入框不会撤销旧密钥。
- **Orca 与助手。** 填写模型服务地址和密钥后，OrcaBox 通过本机命名管道或 Unix 套接字读取助手启动设置，并尝试同步网关、密钥和支持的模型选择，必要时在打开工作台后重试。Orca 可能独立保存这些值。由启动器打开的进程和继承其环境的子进程也可能读取它们。请只在可信环境中使用，并核对实际服务地址。助手可能使用自身账号或默认服务。
- **助手个人配置。** 使用自定义网关和密钥时，安装或保存会按[内置规则](../recipes/gateways.json)更新受支持助手的用户配置，包括认证选项、模型目录和默认值。无论是否随 ZIP 安装，受支持助手的用户目录都可能被创建或更新，包括部分工具的 `.env` 文件。部分助手由 Orca 在启动时传入密钥。安装器只保留网关声明且匹配已知协议的模型索引，随账号目录更新。独立账号使用的模型列表副本只含模型信息。只向当前账号对应的网关查询目录，打开界面、搜索和从已有列表选择不查询网关。在 Orca 外使用这些助手也可能受影响。[同步范围和文件路径](model-catalog.md)可供核对。
- **配置备份。** 写入前会将要修改的已有助手文件及将被替换的 Orca 启动变量分别备份到凭据目录旁的 `config-backups`。Windows 默认位置是 `%LOCALAPPDATA%\OrcaBox\config-backups`。原配置、现有配置和备份可能包含明文密钥与私人信息，不会随离线包分发。请勿共享或上传这些文件。需要还原或清理时参阅[卸载指南](uninstall.md)。

## 扩展、传包与第三方

导入本地技能、MCP 或 Orca 插件时会复制所选目录中的文件。团队规则、自定义智能体和快捷指令会保存正文副本，并按[目标表](team-extensions.md)写入当前用户的助手配置目录。这些文档和团队技能会同步到所有支持对应能力的助手，包括未随包安装的助手。新建对话时，助手可能读取这些规则、角色及提示词。已有不同内容会先完整备份到本机 `OrcaBox/config-backups`，随后覆盖。备份可能含私人内容，请妥善保管。规则和提示词可能随对话发送给所选的模型服务。**完整离线包和扩展更新包会同时带入打包器中的团队及个人扩展**，包括工具参数、HTTP MCP 地址和本地文件。管理员生成的分发版应用只携带选中的团队方案与相关配置，不自动携带个人扩展或服务密钥。请先移除扩展文件、参数和地址中手工写入的口令、令牌或私有数据。输出文件由你决定是否传给他人。

安装或回滚时可能启动 Orca、注册本地插件、执行助手版本检查和本地 MCP 握手。Orca 插件中的代码可能以当前用户的权限运行。安装器会展示需要确认的权限，用户确认前不安装此类插件。检查用临时目录和受限环境，未对这些程序做网络隔离。OrcaBox 的本地检查会跳过 HTTP MCP。后续 Orca、助手、模型提供方和 MCP 可按其设置处理提示词、文件、工具输入输出或账号数据。参见 [Orca 隐私政策](https://orca.dev/privacy)和[遥测控制](https://orca.dev/docs/telemetry)，另请核对所选服务及组织的政策。

如果 Windows 发布程序带有有效数字签名，该签名仅适用于相应 EXE。随附的 `builtin.orcabox`、分发 ZIP、离线包、配置和扩展不因此获得发布者背书。请核对交付来源及通过可信渠道取得的摘要。

本机缓存可在打包器中清理。配置、密钥、历史副本和输出文件可能保留到手动删除。各平台位置、解除绑定及删除方法见[卸载说明](uninstall.md)。删除本机副本无法撤回已交付的文件或清除第三方记录。

## English summary

OrcaBox has no project-operated analytics or crash reporting. Its web UI listens on loopback. The packer automatically refreshes stale catalogs and downloads selected dependencies from third parties. The installer can save credentials locally before installation. Completing service setup or refreshing the model list sends a bearer key to the chosen gateway. OrcaBox caches model IDs locally, can choose a single available model automatically and updates [supported assistants](model-catalog.md), affecting standalone use. Keys are access-restricted but unencrypted and may persist in Orca, assistant settings and their local backups. Installed tools may communicate independently. Review extensions before sharing bundles. See [uninstallation](uninstall.md) for restoration and removal.
