# 卸载 OrcaBox · Uninstallation

**只用过打包器，或只打开过安装器但没有部署组件？** 关闭应用后可直接看第 4 节。如果已经填写过网关和密钥，也请检查本机凭据。

已部署组件时，先等安装、升级或回滚完成，记录安装目录、已装助手和扩展。保存工作，备份个人文件。不要仅凭文件名删除整个目录。以下步骤只针对本次安装，若要保留 Orca 或其他 OrcaBox 安装，请保留它们仍在使用的文件和设置。

## 1. 确认安装目录

以安装器显示的路径和目录中的 `.orcabox-state.json` 为准。核对其中的 `installDir`、助手及扩展清单。安装记录可能含服务地址和私有路径，请勿公开。

| 系统 | 可能的安装位置 |
| --- | --- |
| Windows | 所选磁盘的 `OrcaBox` 文件夹，例如 `D:\OrcaBox`。首次接入已注册的 Orca 时，工具也可能在第 4 节的 `offline-installer\tools` 或 `offline-installer\user\tools`。 |
| macOS、Linux | 通常为 `~/OrcaBox`，也可能是自选目录。 |

如果存在 `.orcabox-transaction.json` 或有未完成的切换，请先用安装器恢复或完成操作。组件回滚会保留当前服务配置，不能代替卸载。

## 2. 解除 Orca 中的绑定

先关闭 OrcaBox 窗口、助手和相关终端。若使用 `--headless`，在启动它的终端停止进程。用 Orca 自己的入口打开工作台，检查实际使用过的本机配置。

1. 在 [Orca 设置](https://orca.dev/docs/settings)的智能体启动环境中检查所有已配置的助手，包括未随包安装的助手。仅移除 OrcaBox 配置的 `OPENAI_BASE_URL`、`ANTHROPIC_BASE_URL`、`OPENAI_API_KEY`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_API_KEY`、`CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST`、`ORCABOX_GATEWAY_URL` 和 `ORCABOX_API_KEY`。若配置了内容生成接口，请一并检查 `GOOGLE_GEMINI_BASE_URL` 与 `GEMINI_API_KEY`。如启用了网关目录，也请对照[配置规则](../recipes/gateways.json)各助手的 `environment` 字段还原相关启动变量。已有自定义值被替换时，可检查备份目录中 `orca/agentDefaultEnv.json` 对应助手的原值。其他环境变量、账号和项目设置保留。需要停用的密钥还应到服务提供方撤销。
2. 需要恢复默认打开方式时，在设置中改回原偏好。OrcaBox 可能在 `~/.orca/settings.json` 或活动用户配置的 `Orca/profiles/<ID>/settings.json` 中把 `agents.openAs` 设为 `chat`。只还原该项，保留完整配置文件和会话。
3. 在[插件的已安装列表](https://orca.dev/docs/plugins/overview)中核对 **OrcaBox MCP Bundle**（`local.orcabox-mcp-bundle`）。确认其他安装未使用后，在该插件菜单选择「移除」。安装器可能启用了插件系统，如有其他插件在用，请保持启用。
4. 如果还安装了 [Orca 自带技能](https://orca.dev/docs/cli/skills)，可在 Orca 的技能页核对副本及位置。仅删除确认由本次安装新增且不再使用的副本。保留已有、手工修改或由其他工具管理的技能。

若启动参数中有指向 `OrcaBox/launch/claude-code.json` 的 `--settings` 参数，请先移除这一项，保留其余自定义参数。确认没有助手再引用它后，可删除该模型列表副本。

完成后退出 Orca。若选过模型，请检查 Orca 中各助手的默认模型。删除本机密钥文件不会自动清除 Orca 和助手已保存的设置。

请按[配置文件清单](model-catalog.md)检查用户目录和 `.env` 文件。仅删除由本次安装写入的项，保留原有服务和其他变量。凭据目录下的 `*.ready` 是启动器检查配置写入结果的标记，移除对应凭据时可一并删除。

### 还原助手配置

先退出相关助手，再核对当前用户主目录下的文件。已有文件在修改前备份至第 4 节凭据目录同级的 `config-backups`，Windows 通常为 `%LOCALAPPDATA%\OrcaBox\config-backups`。按修改时间找到对应子目录，里面保留了原相对路径。多次保存可能有多份备份。请先留存当前文件，只还原需要的设置，以免覆盖后续修改。

| 助手 | 检查位置 | 要还原的内容 |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json` | 恢复原有 `modelPicker`、`model` 和 `env` 中的网关、认证、模型及网络设置 |
| Pi | `~/.pi/agent/models.json` 和 `~/.pi/agent/settings.json` | 核对 `providers.orcabox`、`defaultProvider` 和 `defaultModel` |
| Codex | `~/.codex/config.toml`、`~/.codex/orcabox-models.json` | 核对 `model_catalog_json`、`model_provider`、`model` 和 `[model_providers.orcabox]`，先解除路径引用再清理文件 |
| 其他助手 | [完整配置文件表](model-catalog.md) | 逐项检查模型目录、默认值、允许列表、凭据及提供方设置。还原原先的模型选择和访问策略 |

首次创建的文件没有旧副本。只移除确认由本次安装添加且不再使用的字段，保留个人设置、账号和会话。备份可能含明文密钥，确认恢复完成后妥善保管或删除不再需要的副本。

## 3. 移除命令路径、技能链接和组件

**用户 PATH**

- Windows 在「编辑账户的环境变量」中编辑用户 `Path`，仅移除本次安装新增的 `<安装目录>\bin`。如果还要移除 Orca CLI，核实后再删除对应的 `resources\bin` 条目。保留系统 PATH、原有条目和仍使用的 Orca 路径。
- macOS、Linux 检查 `~/.profile`、`~/.bashrc`、`~/.bash_profile` 和 `~/.zshrc`。只删除由 `# OrcaBox` 标记、下一行确实指向本次安装目录的 PATH 追加块。除 `<安装目录>/bin` 外，macOS 还可能指向 `orca/Orca.app/Contents/Resources/bin`，Linux 可能指向 `orca/squashfs-root/resources/bin`。Linux 使用 `orca-ide`，请保留系统读屏器 `orca`。

**团队扩展**

查看安装记录中的 `extensions`、`extensionFiles` 和 `plugins`，对照[团队文档和技能目录表](team-extensions.md)核对所有目标，包括未随包安装的助手。先保留后续个人修改。`extensionFiles` 中有 `backupId` 时，可在 `OrcaBox/config-backups/<backupId>/<相对路径>` 找到覆盖前的完整文件。多次更新后可逐次回滚，或按时间查找首次覆盖前的备份。`created` 为真且内容未改动的文件可单独移除。原来就存在且内容相同的文件应保留。角色、指令和共享技能文件也应逐项核对。

在 Orca 插件页核对本地来源、标识和版本。无需再使用的插件可先停用，确认不再需要插件数据后再移除。回滚可能仅停用新增插件。

**技能链接**

按[技能目录表](team-extensions.md#技能目录)检查共享和独立目录。旧版还可能在 `.codex/skills`、`.pi/agent/skills` 和 `.config/opencode/skills` 留有链接。Windows 的用户目录为 `%USERPROFILE%`。逐项核对链接类型及目标，仅解除指向本次安装目录下 `skills/builtin/<ID>` 或 `skills/user/<ID>` 的 Windows 目录联接或 Unix 符号链接。不要进入链接后删除内容。保留普通文件夹、不明链接及所有技能父目录。

**工作台与组件**

- 已注册、复用或原位升级的 Windows Orca 可继续保留。若本次新装了 `<安装目录>\desktop` 中的 Orca 且也要移除它，请先在 Windows「设置 → 应用 → 已安装的应用」核对 Orca 并使用其卸载入口。保留工作台时也要保留它所在目录。不要手动删除注册表项。
- macOS、Linux 若要一并移除随包部署的工作台，只处理本次安装目录下的 `orca` 中对应的应用副本和载荷。保留其他位置的 Orca，尤其是系统应用目录中的独立安装。
- 先另存个人修改与自建命令。助手启动脚本中的 `.key` 文件路径可用于确认第 4 节要处理的凭据，请在移除脚本前记下对应文件名。
- 对照安装记录，移除本次生成的 `bin/OrcaBox-Start`（Windows 为 `.exe`）、助手启动脚本，以及 `agents`、`runtimes`、`skills`、`mcps`、`orca-mcp-plugin` 和 `orca` 下确认归此安装所有的文件。确认不再需要回滚时，再清理本次的 `backups` 快照、`.orcabox.lock` 和安装记录。重新打开终端确认路径已生效。

## 4. 清理本机数据和下载文件

| 系统 | 应用数据根目录 | 凭据目录 |
| --- | --- | --- |
| Windows | `%APPDATA%\OrcaBox` | `%LOCALAPPDATA%\OrcaBox\credentials`。没有本地应用数据路径时回退到 `%APPDATA%\OrcaBox\credentials`。 |
| macOS | `~/Library/Application Support/OrcaBox` | 左列根目录下的 `credentials` |
| Linux | `$XDG_CONFIG_HOME/OrcaBox`，未设置时为 `~/.config/OrcaBox` | 左列根目录下的 `credentials` |

- `--data-dir` 只替换应用数据根目录，不迁移凭据。检查根目录下的 `online-packer` 和 `offline-installer`，分发版数据在各自的 `user` 子目录。先确认其中的 `tools`、扩展副本和预设是否还需要。可在打包器内清缓存，或退出后清理对应实例的 `cache`、`cache.lock`、`catalog.json`、`recipe-feed.json`、`settings.json` 和已备份的 `assets` 扩展副本。
- 凭据目录可能供多个安装共用。对照第 3 节记下的文件名，仅删除确认不再使用的 `.key`。只有确认所有安装、待安装配置和旧快照都不再需要这些密钥时，才清理剩余 OrcaBox 凭据。不要把密钥内容贴到日志或工单中。
- Windows 若有 `%LOCALAPPDATA%\OrcaBox\orca-backups`，其中可能包含个人历史和配置。请单独决定是否安全保留或删除这些备份。请勿删除用户的 `.orca`、Orca 配置目录、个人项目或原始技能目录。
- 删除不再需要的打包器、安装器、分发版伴随文件 `builtin.orcabox`、分发 ZIP 和离线包。默认输出目录为 `~/Downloads/OrcaBox`。若仍有 `--url-file` 指定的启动链接文件，一并清理。有关数据范围见[隐私说明](privacy.md)。

## English summary

Identify the installation using its state file and back up personal work. Remove only OrcaBox-added agent environment entries, the local MCP plugin, PATH entries and verified skill links. Keep existing Orca installations and user profiles. Use Windows Installed Apps if you also want to remove a newly installed Orca desktop. Review the platform-specific data and credential locations above, revoke unused keys and remove only files owned by this installation.
