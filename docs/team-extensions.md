# 团队扩展

在打包器或安装器打开「管理员配置 → 团队扩展」，选择分类，点「添加内置」。新增项会自动加入当前方案。分发给其他团队前，可切换方案并按需打开或关闭各项。

| 想实现的效果 | 分类 | 要准备的内容 |
| --- | --- | --- |
| 让助手遵守同一套写作、代码或审查规范 | 团队规则 | `AGENTS.md`、`CLAUDE.md` 或直接粘贴正文 |
| 增加可以委派任务的角色，如审查员 | 自定义智能体 | 名称、职责和调用名，如 `auditor` |
| 复用一段提示词，如整理会议纪要 | 快捷指令 | 调用名 `minutes` 和提示词。在支持的助手中输入 `/minutes`，可用 `$ARGUMENTS` 代表输入 |
| 给 Orca 增加主题、快捷键、面板等 | Orca 插件 | 带 `orca-plugin.json` 的 v2 插件目录，包含已构建的文件和所需依赖 |
| 共享有配套资源的操作流程 | 技能 | 带 `SKILL.md` 的目录 |
| 连接工具或内网服务 | MCP | 本地程序及依赖、内网地址，或由外网端准备的 npm / Python 包 |

[AGENTS.md](https://developers.openai.com/codex/guides/agents-md/) 用来说明工作规则。若文件只针对一个项目，留在该项目中即可。导入「团队规则」后会应用到当前用户的多个项目。在添加扩展时导入 `AGENTS.md`、`CLAUDE.md` 或其他已登记的规则文件，窗口会自动切到「团队规则」。需要能独立委派任务的助手时，用[自定义智能体](https://developers.openai.com/codex/subagents/)。

## 交付和使用

1. **整理内容**。规则、角色、指令可直接填写，或导入不超过 128 KiB 的 UTF-8 Markdown 或文本。角色和指令还可导入含正文的 TOML、JSON 或带 YAML 文件头的定义。结构化文件使用 `developer_instructions` 或 `prompt` 指定正文。角色和指令导入会提取名称、描述与正文，忽略文件头中的工具授权、钩子和指定模型。调用名以小写英文字母开头，可含数字和短横线，最多 48 字符。留空会自动生成。
2. **选择交付方式**。外网打包器的完整包和扩展更新包会包含当前方案及打包者的个人扩展。仅更新扩展时，选择「扩展更新包」可以省去工作台和助手程序。管理员点「生成分发版应用」只固化当前团队方案。内网版也可随安装器分发本地扩展。单独导出方案配置不会复制资源文件。
3. **安装**。把离线 ZIP 直接交给配套安装器。安装器会合并离线包、内网方案和个人扩展。同一项优先采用个人版本，其次是内网方案。已部署的扩展不会因为新 ZIP 省略了它而被删除。
4. **开始使用**。在安装完成页或首页展开「查看用法」，再到助手中新建对话。不同助手支持的入口不同。命令只提供提示词，安装器不会执行其中的指令。实际执行工具仍受助手自己的权限设置约束。

分发版的「我的个人扩展」只显示接收方自己添加的项目。管理员启用的团队扩展仍会随应用加载。安装器的离线包清单只列出 ZIP 的内容，安装器内置的扩展会在安装或更新时合并。仅打开安装器或保存服务配置不会部署扩展。

更新已经发出去的应用时，请用新版打包器或安装器打开原方案，再点「生成分发版应用」。旧分发文件不会自动更新。接收方打开新版安装器后，可点「新手引导」重新查看如何选择离线 ZIP。

## 插件权限

导入时会复制插件目录。先移除开发缓存、私有配置和密钥，确保不联网也能加载。安装器用本机 [Orca CLI](https://orca.dev/docs/plugins/overview) 检查插件。纯静态内容通过检查后可直接安装。含代码或需要授权的插件会显示「待确认」。展开「查看 Orca 插件权限」，核对标识及所需权限，确认可信后再安装。可暂时不授权。

OrcaBox 不会借用 MCP 的授权来安装其他插件。确认时会重新核对文件摘要、插件版本和权限。如果本机已有其他来源的同名插件，或用户已停用该插件，保留原设置。若工作台版本不支持当前插件或插件系统未启用，在 Orca 中检查后再点「重新检查插件」。

## 团队规则如何生效

在「团队规则」中导入 `AGENTS.md` 一次即可。安装器按[内置的 Orca 助手目录](../recipes/orca-agents.json)同步到当前用户。无需勾选助手、填写网关或预先安装对应的 CLI。即使 ZIP 中只有一个助手，其他受支持的助手以后按默认配置启动时也能读取规则。

- **已有规则会先备份，再整份覆盖**，包括手动修改过的规则。文件内容相同时跳过写入。目标缺失时直接创建。某个文件无法安全备份或替换时保留原件，并在安装提示里列出相对路径。其他文件仍会继续同步。
- **只处理当前用户的规则文件**。项目目录、其他规则文件、模型凭据和聊天记录不在此操作范围。没有启用团队规则的全新安装不会生成这些文件。以前装过的规则仍按组件更新策略保留。
- **生效时间**。安装后新建对话。多个规则按部署清单顺序用空行连接。可在「查看用法」里查看文件同步结果。助手版本、自定义配置目录、项目规则、上下文长度和原生规则开关仍可能影响读取。
- **恢复**。备份位于当前用户的 `OrcaBox/config-backups/<批次>/`，沿用原相对路径。Windows 默认目录为 `%LOCALAPPDATA%\OrcaBox\config-backups`。每次更新都能按上一份安装记录回滚，恢复之前的原文件或移除这次新增的规则。若随后手动修改了规则，回滚会保留修改并提示。需要手动还原时参见[卸载指南](uninstall.md)。

### 规则文件对照

以 Orca 1.4.327 的 47 个启动入口为基准，43 个入口对应 38 份规则文件。表中路径相对于用户主目录。共用同一文件的入口只写入和备份一次。若本来就有优先级更高的 `AGENTS.override.md`，使用表中注明的优先文件，不主动创建覆盖文件。

| 助手 | 用户级规则文件 |
| --- | --- |
| [Claude Code 和 Claude Agent Teams](https://code.claude.com/docs/en/memory) | `.claude/CLAUDE.md` |
| [CodeBuddy](https://www.codebuddy.ai/docs/cli/memory) | `.codebuddy/CODEBUDDY.md` |
| [OpenClaude](https://github.com/Twigpine/openclaude/blob/main/src/utils/config.ts) | `.openclaude/CLAUDE.md` |
| [Codex](https://developers.openai.com/codex/guides/agents-md/) | `.codex/AGENTS.md`，同目录的 `AGENTS.override.md` 优先 |
| [Autohand](https://docs.autohand.ai/working-with-autohand-code/agents-md) | `.autohand/AGENTS.md` |
| [OpenCode 和 OpenCode 2](https://opencode.ai/docs/instructions) | `.config/opencode/AGENTS.md` |
| [MiMo Code](https://mimo.xiaomi.com/mimocode/rules) | `.config/mimocode/AGENTS.md` |
| [MiniMax Code](https://github.com/MiniMax-AI/minimax-code/blob/main/packages/local-runtime-v2/src/service/turn-system/persistence/global-instructions.ts) | `.minimax/AGENTS.md` |
| [Pi](https://github.com/earendil-works/pi/tree/main/packages/coding-agent) | `.pi/agent/AGENTS.md`，同目录的 `AGENTS.override.md` 优先 |
| [OMP](https://github.com/can1357/oh-my-pi/blob/main/docs/context-files.md) | `.omp/agent/AGENTS.md` |
| [Qoder](https://docs.qoder.com/cli/memory) | `.qoder/AGENTS.md` |
| [Qoder 国内版](https://docs.qoder.cn/cli/memory) | `.qoder-cn/AGENTS.md` |
| [Gemini CLI](https://geminicli.com/docs/cli/gemini-md/) 和 [Antigravity](https://antigravity.google/docs/rules/) | `.gemini/GEMINI.md` |
| [Goose](https://github.com/aaif-goose/goose/blob/main/crates/goose/src/hints/load_hints.rs) 和 [Cline](https://docs.cline.bot/customization/cline-rules) | `.agents/AGENTS.md` |
| [Amp](https://ampcode.com/docs/customize/agents-md) | `.config/amp/AGENTS.md` |
| [Kilo](https://kilo.ai/docs/customize/custom-instructions) | `.config/kilo/AGENTS.md` |
| [Kiro](https://kiro.dev/docs/steering/) | `.kiro/steering/AGENTS.md` |
| [Crush](https://crush.charm.land/advanced/global-context/) | `.config/crush/CRUSH.md` |
| [Auggie](https://docs.augmentcode.com/setup-augment/guidelines) | `.augment/rules/AGENTS.md` |
| [Codebuff 和 Freebuff](https://github.com/CodebuffAI/freebuff/blob/main/sdk/README.md) | `.AGENTS.md`，文件名以点开头 |
| [Command Code](https://commandcode.ai/docs/memory) | `.commandcode/AGENTS.md` |
| [Continue](https://github.com/continuedev/continue/blob/main/extensions/cli/src/systemMessage.ts) | `.continue/rules/AGENTS.md` |
| [Droid](https://docs.factory.com/harness/agents-md) | `.factory/AGENTS.md` |
| [Kimi Code](https://moonshotai.github.io/kimi-code/en/customization/agents.html) | `.kimi-code/AGENTS.md` |
| [Mistral Vibe](https://docs.mistral.ai/vibe/code/cli/agents) | `.vibe/AGENTS.md` |
| [Qwen Code](https://qwenlm.github.io/qwen-code-docs/en/users/features/memory/) | `.qwen/QWEN.md` |
| [Rovo Dev](https://support.atlassian.com/rovo/docs/use-memory-in-rovo-dev-cli/) | `.rovodev/AGENTS.md` |
| [GitHub Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-custom-instructions) | `.copilot/copilot-instructions.md` |
| [Grok](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/01-getting-started.md) | `.grok/AGENTS.md` |
| [Devin](https://docs.devin.ai/cli/extensibility/rules) | `.config/devin/AGENTS.md` |
| [Ante](https://docs.antigma.ai/zh-Hans/extend/agents-md/) | `.ante/AGENTS.md` |
| [TRAE](https://docs.trae.cn/cli_personal-settings) | `.trae/AGENTS.md` |
| [Muse Code](https://dev.meta.ai/docs/muse-code/configuration) | `.config/muse/AGENTS.md` |
| [ZCode](https://zcode.z.ai/cn/docs/agents) | `.zcode/AGENTS.md` |
| [Prime Agent](https://github.com/PrimeIntellect-ai/prime-agent/blob/main/crates/pa-core/src/resources/mod.rs) | `.prime/agent/AGENTS.md` |
| [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/context/agent-instructions/README.md) | `.dsh/AGENTS.md` |
| [Reasonix](https://github.com/esengine/DeepSeek-Reasonix/blob/studio/docs/GUIDE.md) | macOS 和 Linux 用 `.reasonix/rules/AGENTS.md`，Windows 用 `AppData/Roaming/reasonix/rules/AGENTS.md` |
| [Jcode](https://github.com/1jehuang/jcode/blob/main/docs/SYSTEM_PROMPT_CONFIG.md) | `.jcode/prompt-overlay.md` |

下列 4 个入口暂不自动覆盖。[Aider](https://aider.chat/docs/usage/conventions.html) 需要设置读取列表，[Cursor](https://cursor.com/docs/context/rules) 的用户规则由应用设置管理。[Hermes](https://github.com/NousResearch/hermes-agent/blob/main/skills/autonomous-ai-agents/hermes-agent/references/project-context-files.md) 和 [OpenClaw](https://docs.openclaw.ai/concepts/agent-workspace) 的 `AGENTS.md` 有工作区范围。安装器不会用团队规则替换个人记忆、人格配置或工作区文件。

## 自定义智能体和快捷指令

外网打包时的勾选决定随 ZIP 携带哪些程序。安装和更新规则、角色、快捷指令及技能时，使用[完整的 Orca 启动目录](../recipes/orca-agents.json)，即使目标电脑还没有安装相应的 CLI。原生文件和备用技能由同一套[文档格式](../recipes/extensions.json)生成。

- 想委派一次代码审查时，在支持子智能体的助手中选择 `auditor`。没有原生入口的助手可查找 `role-auditor` 技能，当前对话会按审查员的要求处理任务。技能不会创建独立的子智能体。
- 想复用会议纪要提示词时，可在支持的助手中输入 `/minutes`，也可以在技能列表查找 `minutes`。安装器会按目标格式转换 `$ARGUMENTS` 参数占位符。部分客户端只支持文本提示。
- 安装后新建对话。助手版本、权限、个人配置目录和技能发现开关可能影响可见性。「查看用法」统计实际写入或内容已一致的文件数。多个入口共用一个文件时只计一次。

### 目标对照

下表以 Orca 1.4.327 的 47 个启动入口为基准，路径相对于当前用户主目录。32 个入口配置原生角色，14 个通过技能提供角色指引。26 个入口配置原生指令或提示词，20 个通过技能提供指令。两项各覆盖 46 个入口。统计反映安装器的写入方案，实际入口取决于客户端版本。

| 助手 | 自定义智能体 | 快捷指令 |
| --- | --- | --- |
| Claude Code 和团队入口 | [`.claude/agents/<调用名>.md`](https://code.claude.com/docs/en/sub-agents) | [`.claude/commands/<调用名>.md`](https://code.claude.com/docs/en/slash-commands) |
| CodeBuddy | [`.codebuddy/agents/<调用名>.md`](https://www.codebuddy.ai/docs/cli/sub-agents) | [`.codebuddy/commands/<调用名>.md`](https://www.codebuddy.ai/docs/cli/slash-commands) |
| OpenClaude | [`.openclaude/agents/<调用名>.md`](https://github.com/Twigpine/openclaude/blob/main/src/utils/markdownConfigLoader.ts) | `.openclaude/commands/<调用名>.md` |
| Codex | [`.codex/agents/<调用名>.toml`](https://developers.openai.com/codex/subagents/) | 技能 |
| Autohand | [`.autohand/agents/<调用名>.md`](https://docs.autohand.ai/working-with-autohand-code/import) | [`.autohand/commands/<调用名>.md`](https://docs.autohand.ai/working-with-autohand-code/slash-commands) |
| OpenCode 两个入口 | [`.config/opencode/agents/<调用名>.md`](https://opencode.ai/docs/agents/) | [`.config/opencode/commands/<调用名>.md`](https://opencode.ai/docs/commands/) |
| MiMo Code | [`.config/mimocode/agents/<调用名>.md`](https://mimo.xiaomi.com/mimocode/agents) | [`.config/mimocode/commands/<调用名>.md`](https://mimo.xiaomi.com/mimocode/commands) |
| MiniMax Code | [`.minimax/agents/<调用名>/agent.md`](https://github.com/MiniMax-AI/minimax-code/blob/main/packages/local-runtime-v2/src/service/agent/storage/canonical-agent-config.ts) | 技能 |
| Pi | 技能 | [`.pi/agent/prompts/<调用名>.md`](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/prompt-templates.md) |
| Oh My Pi | [`.omp/agent/agents/<调用名>.md`](https://github.com/can1357/oh-my-pi/blob/main/docs/config-usage.md) | [`.omp/agent/prompts/<调用名>.md`](https://github.com/can1357/oh-my-pi/blob/main/site/src/docs/pages/customize/prompt-templates.mdx) |
| Qoder | [`.qoder/agents/<调用名>.md`](https://docs.qoder.com/cli/subagent) | [`.qoder/commands/<调用名>.md`](https://docs.qoder.com/cli/commands) |
| Qoder 国内版 | [`.qoder-cn/agents/<调用名>.md`](https://docs.qoder.cn/user-guide/custom-agent) | [`.qoder-cn/commands/<调用名>.md`](https://docs.qoder.cn/cli/commands) |
| Gemini CLI | [`.gemini/agents/<调用名>.md`](https://geminicli.com/docs/core/subagents/) | [`.gemini/commands/<调用名>.toml`](https://geminicli.com/docs/cli/custom-commands/) |
| Antigravity | [`.gemini/config/agents/<调用名>.md`](https://antigravity.google/docs/subagents/) | 技能 |
| Kilo Code | [`.config/kilo/agents/<调用名>.md`](https://kilo.ai/docs/customize/custom-subagents) | `.config/kilo/commands/<调用名>.md` |
| Kiro | [`.kiro/agents/<调用名>.json`](https://kiro.dev/docs/custom-agents/) | [`.kiro/prompts/<调用名>.md`](https://kiro.dev/docs/cli/chat/manage-prompts/) |
| Crush | 技能 | [`.config/crush/commands/<调用名>.md`](https://github.com/charmbracelet/crush) |
| Auggie | [`.augment/agents/<调用名>.md`](https://docs.augmentcode.com/cli/v0/subagents) | [`.augment/commands/<调用名>.md`](https://docs.augmentcode.com/cli/v0/custom-commands) |
| Cline | [`.cline/agents/<调用名>.yaml`](https://github.com/cline/cline/blob/main/apps/cli/src/cli.e2e.test.ts) | [`.cline/workflows/<调用名>.md`](https://docs.cline.bot/getting-started/config) |
| Command Code | [`.commandcode/agents/<调用名>.md`](https://commandcode.ai/docs/agents) | [`.commandcode/commands/<调用名>.md`](https://commandcode.ai/docs/reference/slash-commands) |
| Cursor | [`.cursor/agents/<调用名>.md`](https://cursor.com/docs/context/subagents) | `.cursor/commands/<调用名>.md` |
| Droid | [`.factory/droids/<调用名>.md`](https://docs.factory.com/harness/subagents) | [`.factory/commands/<调用名>.md`](https://docs.factory.com/harness/custom-slash-commands) |
| Kimi Code | [`.kimi-code/agents/<调用名>.md`](https://moonshotai.github.io/kimi-code/en/customization/agents.html) | 技能 |
| Qwen Code | [`.qwen/agents/<调用名>.md`](https://qwenlm.github.io/qwen-code-docs/en/users/features/sub-agents/) | [`.qwen/commands/<调用名>.md`](https://qwenlm.github.io/qwen-code-docs/en/users/features/commands/) |
| Rovo Dev | [`.rovodev/subagents/<调用名>.md`](https://support.atlassian.com/rovo/docs/use-subagents-in-rovo-dev-cli/) | 技能 |
| GitHub Copilot CLI | [`.copilot/agents/<调用名>.agent.md`](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/create-custom-agents-for-cli) | 技能 |
| Grok | [`.grok/agents/<调用名>.md`](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-shell/README.md) | [`.grok/commands/<调用名>.md`](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/08-skills.md) |
| Ante | [`.ante/agents/<调用名>.md`](https://docs.antigma.ai/extend/subagents/) | 技能 |
| Trae | [`.trae/agents/<调用名>.md`](https://docs.trae.cn/cli_subagents) | 技能 |
| Muse Code | [`.config/muse/agents/<调用名>.md`](https://dev.meta.ai/docs/muse-code/agents) | 技能 |
| ZCode | [`.zcode/agents/<调用名>.md`](https://zcode.z.ai/en/docs/subagents) | [`.zcode/commands/<调用名>.md`](https://zcode.z.ai/en/docs/commands) |
| Prime Agent | 技能 | [`.prime/agent/prompts/<调用名>.md`](https://github.com/PrimeIntellect-ai/prime-agent/blob/main/crates/pa-core/src/skills/prompt_templates.rs) |
| Reasonix | 技能 | [`.reasonix/commands/<调用名>.md`†](https://github.com/esengine/DeepSeek-Reasonix/blob/studio/docs/GUIDE.md) |
| Jcode | [`.jcode/agents/<调用名>.md`](https://github.com/1jehuang/jcode) | 技能 |

† Reasonix 在 Windows 使用 `AppData/Roaming/reasonix/commands/<调用名>.md`。Kiro 的文件提示词也可通过 `@调用名` 引用。Cursor 的不同客户端对用户级目录的发现存在差异。

Goose、Amp、Codebuff、Freebuff、Continue、Mistral Vibe、Hermes、OpenClaw、Devin 和 DeepSeek Harness 两项均按技能分发。Aider 没有确认可自动发现的用户级角色、指令或技能入口，安装器会跳过。

### 技能目录

遵循 [Orca 技能目录声明](https://github.com/stablyai/orca/blob/v1.4.327/src/shared/skills/installation/skill-install-providers.ts)及 [Hermes 的用户级目录](https://hermes-agent.nousresearch.com/docs/user-guide/skills/bundled/software-development/software-development-hermes-agent-skill-authoring)。多个助手共用 `.agents/skills` 时只创建一个链接。单独读取技能的入口使用下面的目录。

| 助手 | 目录 | 助手 | 目录 |
| --- | --- | --- | --- |
| Claude Code 和团队入口 | `.claude/skills` | OpenClaude | `.openclaude/skills` |
| Cursor | `.cursor/skills` | Continue | `.continue/skills` |
| Trae | `.trae-cn/skills` | Grok | `.grok/skills` |
| Auggie | `.augment/skills` | ZCode | `.zcode/skills` |
| CodeBuddy | `.codebuddy/skills` | Kiro | `.kiro/skills` |
| Antigravity | `.gemini/config/skills` | Hermes | `.hermes/skills` |

完整技能包由 OrcaBox 托管，通过 Windows 目录联接或 Unix 符号链接共享。已有的个人目录、无关链接会保留并提示。角色和指令的技能入口写在相应技能目录的 `role-<调用名>/SKILL.md` 和 `<调用名>/SKILL.md`。随包提供的完整技能优先使用同名入口，原生角色和指令仍会生成。指令和角色的技能入口冲突时优先指令。

### 备份与恢复

团队规则、原生角色、快捷指令和它们生成的 `SKILL.md` 使用同一套备份策略。待写内容不同时，先把已有文件原样备份到 `OrcaBox/config-backups/<批次>/<原相对路径>`，再整份覆盖。手动编辑过的文件也会先备份。内容相同则复用现有记录。无法备份时保留原件，继续处理其他文件。

回滚会核对摘要并恢复上一次安装前的内容，包括原来的空文件。只移除能确认由本次安装创建且未被修改的文件。安装后又手动编辑过的文件会保留并提示。新增插件只有在来源和内容均与记录吻合时才会停用，插件数据会保留。若恢复的插件需要授权，请再次核对权限。
