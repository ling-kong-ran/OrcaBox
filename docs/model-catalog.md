# 网关模型管理

打开安装器的「内网安装 → Orca 服务配置」。安装记录完整时，已装助手无需重装或重新导入 ZIP。

1. **第一次使用**，填写网关地址和密钥，按回车或离开输入区。**从旧版升级**，直接点一次「获取模型」，可沿用已保存的密钥。
2. 从「默认模型」选择，修改会自动保存。超过 12 项时可以搜索。搜索按名称片段筛选，保留当前默认项，不会发出网络请求或保存搜索文字。
3. 从安装器打开 Orca。如果 Orca 正在运行，保存工作后确认重启，再新建聊天或终端。已打开的会话可能继续使用原模型。安装完成页和重启对话框也可以获取和选择模型。

## 哪些助手会更新

ZIP 决定安装或更新哪些程序。预览 ZIP 不会修改本机。填写服务地址和密钥后，安装器使用同一份网关配置同步[内置清单](../recipes/orca-agents.json)中的全部 47 个 Orca 启动项，包含本次包中没有的助手。未安装的程序不会被下载或创建启动器。

安装器会按[配置规则](../recipes/gateways.json)检查 **33 种原生配置，覆盖 35 个启动项**。其中两组启动项共用配置。这些配置都支持同步模型目录，部分助手仍会保留自己的候选项。是否写入取决于网关协议、服务地址、模型名称和本机文件能否安全更新。展开「查看已写入的助手」可核对结果。

获取模型列表前，安装器会先写入只需要地址和密钥的配置。依赖模型目录或默认项的助手会等数据齐备后再设置。写入用户目录后，在 Orca 外运行对应 CLI 也可能受影响。

## 内网排查

1. 按管理员提供的地址填写，保留 `http://` 或 `https://` 及路径前缀。纯 HTTP 连接不使用 TLS 证书。使用 HTTP 时请确认所在网络可信。
2. 点「获取模型」。若提示连不上、超时、账号无权限或服务路径错误，请按具体提示检查。已列出模型只能证明查询接口可用，聊天还需要网关接受相应的请求格式。
3. 选择默认模型，通过安装器确认重启 Orca，新建聊天。若只有默认项或仍提示网页登录，请先查看工作台同步结果，再刷新模型选择器。对于使用独立账号目录的 Claude，安装器通过 [Orca 启动参数](https://github.com/stablyai/orca/blob/v1.4.327/src/main/claude/model-catalog/claude-model-catalog-probe.ts)传递仅含模型目录和默认值的[会话设置文件](https://code.claude.com/docs/en/settings)。密钥和服务地址通过启动环境传递。已有自定义 `--settings` 的用户保留原文件和参数。

## 列表从哪里来

安装器只向当前账号对应的网关请求 `GET /v1/models`，保留服务地址的路径前缀。目录按原始 ID 去重并区分大小写，保留组织前缀、多级路径和版本后缀。两个不同前缀下的同名模型是两个选项。

- 有明确的非对话用途标记时会过滤。其余条目按网关返回的可见范围展示。获取列表不会发送测试对话，也不能验证每个模型都支持目标助手需要的协议、工具调用或权限。
- 刷新会保留仍在列表中的默认项。没有选择且只有一个模型时自动选中。若原默认模型下架，本次刷新会清空选择并提示重选。
- 同一账号刷新失败或分页不完整时，保留上一次成功的目录。网关明确返回空目录时清空旧项。换网关或换密钥后，原账号的选项立即失效。
- 本机保存目录供断网后查看和选择。新建会话向模型发送消息仍需要连接内网服务。目录、密钥和用户选择均不随打包器生成的离线包或管理员导出的应用分发。

## 同步范围

OrcaBox 中所有助手共用同一份列表和默认值。安装器使用 [Orca 的启动设置](https://github.com/stablyai/orca/blob/v1.4.327/src/shared/agent-launch/choices/agent-launch-settings.ts)设置已登记助手的默认项。[Orca 的模型选择器](https://github.com/stablyai/orca/blob/v1.4.327/src/main/runtime/rpc/methods/structured-sessions/catalog/structured-agent-session-options-read.ts)还会读取助手上报的目录以及已有会话记录。设置了默认值不代表每个助手的内置选项都能隐藏。

支持原生目录的助手使用[内置配置规则](../recipes/gateways.json)。规则声明保存位置、目录结构、连接参数及本地选择值。网关只提供数据，无法指定文件、命令或配置模板。需要本地别名时，发送给网关的实际模型字段保留原始 ID。

| 助手 | 用户配置位置 | 同步方式和限制 |
| --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/model-config) | `~/.claude/settings.json` | 在支持 `modelPicker` 的版本中替换内置选项，设置默认模型和服务。 |
| [Pi](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/models.md) | `~/.pi/agent/models.json`、`settings.json` | 更新独立的 `orcabox` 提供方及默认值。保留其他账号，已独立登录的提供方可能仍然可见。 |
| [Codex](https://developers.openai.com/codex/config-reference/) | `~/.codex/config.toml`、`orcabox-models.json` | 使用 `model_catalog_json` 的本地目录，按选择设置默认值和优先级。提供方需要支持 Responses 接口。 |
| [OpenCode](https://opencode.ai/docs/policies/) | `~/.config/opencode/opencode.json` 或同名 JSONC | 使用 V2 提供方和使用策略，仅启用网关。备份后替换旧的提供方设置及对应使用策略，尽量保留其他策略。两种文件同时存在时都更新。 |
| [Kilo](https://kilo.ai/docs/ai-providers) | `~/.config/kilo/kilo.jsonc` 或同名 JSON | 配置自定义提供方及 `enabled_providers`。 |
| [Qwen Code](https://github.com/QwenLM/qwen-code/blob/main/docs/users/configuration/model-providers.md) | `~/.qwen/settings.json` | 配置 OpenAI 兼容模型条目。助手内置登录方式可能另有选项。 |
| [CodeBuddy](https://www.codebuddy.cn/docs/cli/models) | `~/.codebuddy/models.json`、`settings.json` | 配置模型及 `availableModels`。项目设置可能覆盖用户设置。 |
| [GitHub Copilot CLI](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference#providersjson) | `~/.copilot/providers.json`、`settings.json` | 使用自定义提供方和 `wireModel`。订阅模型可能仍然可见。 |
| [Droid](https://docs.factory.com/model-independence/byok) | `~/.factory/settings.json` | 写入 `customModels` 和对应的本地选择值，内置模型可能仍然可见。 |
| [Grok](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/11-custom-models.md) | `~/.grok/config.toml` | 更新自定义目录、允许列表和默认值。组织策略有更高优先级。 |
| [Kimi Code](https://github.com/MoonshotAI/kimi-code/blob/main/docs/en/configuration/config-files.md) | `~/.kimi-code/config.toml` | 自定义模型需要上下文上限。当前规则保守设置为 8192 个 token。保留管理员策略。 |
| [OMP](https://github.com/can1357/oh-my-pi/blob/main/docs/models.md) | `~/.omp/agent/models.yml`、`config.yml` 或同名 YAML | 限制聊天候选范围，辅助任务可能有独立目录。 |
| [MiniMax Code](https://github.com/MiniMax-AI/minimax-code/blob/main/packages/local-runtime/src/runtime/model-resolver-byok.ts) | `~/.minimax/config.yaml` | 写入自定义提供方和默认模型，保留内置提供方。 |
| [Hermes](https://github.com/NousResearch/hermes-agent/blob/main/apps/docs/content/en/user-guide/configuring-models.md) | `~/.hermes/config.yaml` | 使用网关目录并关闭该提供方的重复发现。其他提供方不受此设置约束。 |
| [Aider](https://aider.chat/docs/llms/openai-compat.html) | `~/.aider.conf.yml`、`~/.aider/orcabox-models.json` | 写入 OpenAI 兼容地址、密钥、所选模型和[本地模型资料](https://aider.chat/docs/config/adv-model-settings.html)。可搜索网关模型，内置选项仍可能显示。 |
| [Autohand](https://docs.autohand.ai/working-with-autohand-code/configuration) | `~/.autohand/config.json` | 支持已有的 TOML、YAML 或 YML 文件。存在多份时保留原文件。0.9.16 命令行仍需登录 Autohand 账号，纯离线环境下无法完成首次授权。 |
| [MiMo Code](https://mimo.xiaomi.com/mimocode/models-provider) | `~/.config/mimocode/mimocode.jsonc` | 同步自定义提供方和模型。也识别已有的 `mimocode.json`、`config.json`。 |
| [Command Code](https://commandcode.ai/docs/byok) | `~/.commandcode/providers.json`、`config.json` | 用自定义提供方和完整 ID 设置默认值，并启用 `localOnly`。凭据由启动环境传入。1.100.3 能列出自定义模型，`--print` 模式仍要求登录。 |
| [Ante](https://docs.antigma.ai/reference/catalog-reference/) | `~/.ante/catalog.json`、`settings.json` | 设置兼容接口、首选模型列表和默认值。凭据由启动环境传入。 |
| [Prime Agent](https://github.com/PrimeIntellect-ai/prime-agent/blob/main/scripts/check_live_mcp.py#L178-L198) | `~/.prime/agent/models.json`、`settings.json`、`auth.json` | 同步模型，处理同名认证冲突，保留其他服务。凭据由启动环境传入。 |
| [ZCode](https://github.com/zai-org/ZCode/blob/main/apps/zcode-cli/docs/usage/03-config.md) | `~/.zcode/v2/provider_config.json` | 合并个人提供方规则及默认项，保留其他服务。 |
| [Jcode](https://github.com/1jehuang/jcode/blob/master/src/cli/commands/provider_setup.rs#L404-L500) | `~/.jcode/config.toml` | 写入 OpenAI 兼容提供方、默认服务和默认模型，凭据由启动环境传入。 |
| [OpenClaude](https://github.com/Twigpine/openclaude/blob/main/src/utils/providerProfiles.ts) | `~/.openclaude.json` 或 `~/.openclaude/.config.json` | 合并服务记录，默认项排在最前。如果 ID 含列表分隔符会跳过，防止拆成不同模型。 |
| [Cline CLI](https://github.com/cline/cline/blob/main/sdk/packages/core/src/services/providers/local-provider-service.ts#L601-L643) | `~/.cline/data/settings/providers.json`、`models.json` | 适用于使用本地提供方注册表的 v3 CLI，更新两份文件并保留其他提供方。 |
| [Crush](https://github.com/charmbracelet/crush/blob/main/internal/skills/builtin/crush-config/SKILL.md) | `~/.config/crush/crush.json` 或 `.crush.json` | 设置默认大小模型。凭据由启动环境传入。 |
| [Goose](https://goose-docs.ai/docs/guides/config-files/) | `~/.config/goose/`，Windows 为 `%APPDATA%\Block\goose\config\` | 同步 `custom_providers/custom_orcabox.json` 与 `config.yaml`。凭据由启动环境传入。 |
| [Continue CLI](https://docs.continue.dev/reference) | `~/.continue/config.yaml` | 网关模型排在前面，所选模型排第一。保留个人模型。 |
| [Mistral Vibe](https://docs.mistral.ai/vibe/code/cli/configuration) | `~/.vibe/config.toml`、`.env` | 合并提供方与模型表，设置活动模型别名。 |
| [Reasonix](https://github.com/esengine/DeepSeek-Reasonix/blob/studio/docs/CONFIG_PATHS.md) | `~/.reasonix/`，Windows 为 `%APPDATA%\reasonix\` | 同步 `config.toml` 和 `.env`，保留其他提供方。 |
| [OpenClaw](https://docs.openclaw.ai/concepts/model-providers/custom-providers) | `~/.openclaw/openclaw.json` | 支持 JSON5。更新自定义提供方、可用模型和所选模型，保留其他服务。 |
| [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/user/guide/providers.md#L232-L250) | `~/.dsh/cordis.patch.yml`、`.credentials.yaml` | 合并模型提供方，选定后设置主模型和辅助模型。无界面模式还需要启动环境提供凭据。 |
| [Freebuff](https://github.com/CodebuffAI/freebuff/blob/main/sdk/src/byok.ts) | `~/.config/freebuff/byok/connections.json`、`~/.config/manicode/settings.json` | 每个模型一条连接记录，凭据由启动环境传入。仅允许 HTTPS 或本机回环 HTTP。内网远程 HTTP 会跳过这一项。 |
| [Antigravity CLI](https://antigravity.google/docs/settings/?tab=cli) | `~/.gemini/antigravity-cli/settings.json` | 需要 [Google 内容生成接口](https://ai.google.dev/api/models)。只写入网关明确声明支持该接口的模型。通过 Orca 传入地址、凭据和模型，独立启动时可能需要另选。 |

### 为什么部分助手没有写入

安装器不会根据模型 ID 或服务域名推测协议。网关返回的 `supported_endpoint_types` 包含 `gemini` 或 `generateContent`，或 `supportedGenerationMethods` 包含 `streamGenerateContent`，才能确认内容生成接口。选择的默认模型缺少这项声明时，会跳过需要该协议的助手，保留其他助手的设置。无需为此访问公网。

另有 12 个启动项没有可直接写入的通用网关配置。它们仍可使用各自支持的其他工作台功能。安装器不会给这些启动项分发新网关密钥。

- [Qoder CLI](https://docs.qoder.com/cli/custom-models) 和 [Qoder 国内版](https://docs.qoder.cn/cli/custom-models) 有交互式自定义模型入口，尚未确认稳定的离线导入格式。
- [Gemini CLI](https://developers.googleblog.com/an-important-update-transitioning-gemini-cli-to-antigravity-cli/) 已引导个人用户迁移到 Antigravity，未新增旧客户端网关配置。[Codebuff](https://www.npmjs.com/package/codebuff) 的后继工具 Freebuff 已单独登记。
- [Kiro](https://kiro.dev/docs/cli/authentication/)、[Cursor CLI](https://forum.cursor.com/t/can-i-use-provider-api-keys-with-cursor-cli-agent/149158/9)、[TRAE CLI](https://docs.trae.cn/cli_models)、[Rovo Dev](https://support.atlassian.com/rovo/docs/manage-rovo-dev-cli-settings/) 和 [Devin](https://docs.devin.ai/cli/reference/configuration/config-file) 需要各自的账号流程，或缺少可核实的用户级自定义网关配置。
- [Amp](https://ampcode.com/docs/customize/model-routing)、[Auggie](https://docs.augmentcode.com/models/byok) 和 [Muse Code](https://dev.meta.ai/docs/muse-code/cloud-providers) 的路由、组织密钥或云厂商接入依赖对应服务，无法仅凭内网地址和一个 API 密钥完成配置。

## 保护现有配置

- 安装或点击「获取模型」取得非空列表后，会在备份已有文件的基础上替换冲突的网关设置。能合并的文件尽量保留其他设置。有恢复规则的配置可在备份后重建。涉及多账号、共享列表或凭据的文件无法安全解析时会保留原件。备份失败时保留原文件。单个助手失败不会阻止其余助手写入。
- 仅切换默认模型时保留手动修改过的冲突项。备份可能包含明文密钥。详见[隐私说明](privacy.md)和[还原步骤](uninstall.md)。
- 部分助手从启动环境读取凭据。请通过 OrcaBox 打开的 Orca 或安装目录的 `bin` 启动器使用。只从文件读取地址的助手，需要等该文件更新成功后才能通过启动器读取本次密钥。用户自定义路径、项目级设置、独立账号、组织策略及较旧的 CLI 可能改变效果。
- 「已写入」表示本机配置已更新。「待同步」表示还需通过安装器打开工作台。若助手列表仍显示旧项，请先确认新会话使用的是已安装版本，再点 Orca 模型选择器中的刷新按钮。
