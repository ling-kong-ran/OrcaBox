# OrcaBox 本机接口

两个应用各自监听随机端口，绑定 `127.0.0.1`。下文以 `/api` 为公共前缀。变更请求使用 JSON，错误响应为 HTTP 4xx 或 5xx，正文形如 `{"error":"中文提示"}`。仅外网端链接下载引擎，仅内网端链接安装引擎。请求和响应的字段以 [共享类型](internal/schema/schema.go) 为准。

## 窗口与会话

1. 页面读取 URL 片段中的 `token`，将片段从地址栏移除，并在当前窗口的 `sessionStorage` 保存启动凭据以支持刷新。
2. `POST /session` 提交 `{"token":"…"}`，换取 HttpOnly、SameSite=Strict 会话 Cookie。REST、EventSource 和退出通知均使用该 Cookie。服务端校验主机和浏览器来源。
3. `GET /bootstrap` 返回 `appKind`、`version`、`role`、当前系统与架构、默认目录、待选 ZIP、已装状态、网关、个人扩展、管理员配置、进行中的任务 ID、缓存字节数和告警。详见 [Bootstrap](internal/server/server.go)。使用者版的 `admin` 为 null。Windows 安装器可在 `detectedState` 为空时单独返回 `registeredOrca`。已接入时 `defaultInstallDir` 指向原助手目录，首次接入已注册工作台时指向安装器用户数据目录下的 `tools`。
4. 每份页面生成独立的 32 位十六进制随机编号，通过 `GET /app/events?window=<id>` 建立窗口 SSE 连接。该编号只用于区分页面。服务端每 20 秒发送注释保持连接，连接存续期间不依赖页面定时器。打包及安装进度仍使用独立的任务事件流。
5. 页面切换可见性、暂停或恢复时调用 `POST /app/heartbeat?window=<id>`。后台状态附加 `&background=1`。连接不可用时每 15 秒尝试保活。意外断开后，前台有 90 秒重连时间，后台有 30 分钟。系统长时间休眠后会为尚未关闭的断线页面补足重连时间。
6. 收到 `POST /app/bye?window=<id>` 后释放对应连接。最后一个页面正常关闭后约 2 秒退出，刷新或其他打开的窗口可以继续使用。写入期间推迟退出。无窗口模式保持运行。

## 配置

| 路由 | 请求和结果 |
| --- | --- |
| `GET /presets` | 管理员读取当前方案、全部预设与内置扩展 |
| `PUT /presets` | 提交 `{activeId,presets}`，每个方案含 `id,name,gateway,extraIds`。外网打包器可设置 `defaultAgentIds`，省略或空数组表示使用目录推荐。返回更新后的管理员配置 |
| `POST /guide/dismiss` | 提交 `{}`，在本机记录跳过或完成新手引导。后续启动返回 `guideDismissed: true`，仍可从顶部手动打开。该偏好不会写入分发版 |
| `POST /builtins`、`POST /user-extras` | 提交扩展，返回更新后的 bootstrap。新增内置项会自动加入当前方案 |
| `POST /extension-document` | 提交 `{kind,filename,content}`，返回 `{name,alias,description,content}` 草稿。只解析文本，不保存 |
| `GET /builtins?id=...`、`GET /user-extras?id=...` | 按 ID 读取对应范围的规则、角色或指令正文，返回 `{content}` |
| `PUT /builtins`、`PUT /user-extras` | 提交原 `id` 和完整替换内容。保留类型、调用名或插件标识，更新所有引用该项的方案 |
| `DELETE /builtins`、`DELETE /user-extras` | 提交 `{id}`，返回更新后的 bootstrap。移除内置项时同步清理预设中的引用 |
| `POST /distribute` | 管理员提交 `{outputDir}`，返回 `{outputPath}`。带签名的 Windows 程序导出为 `-User.zip`，解压后应将原样保留的 `-User.exe` 与 `builtin.orcabox` 放在同一目录 |
| `POST /system/pick-folder`、`POST /system/pick-zip` | 可提交 `{requestId}`，使用 32 位十六进制随机标识。返回 `{path}`，取消时为空字符串。ZIP 选择仅用于安装端 |
| `POST /system/cancel-pick` | 提交 `{requestId}`，只取消对应的原生选择窗口。浏览器也会中止原取值请求 |
| `POST /system/open-folder` | 提交 `{path}`，可以是目录或文件 |

扩展请求含 `kind`、`name`、`source`、`target` 和选填的 `description`、`entry`、`args`。技能使用 `skill/local` 和含 SKILL.md 的绝对目录。工具使用 `mcp`，来源可以是本地目录与相对入口、HTTP 服务，或外网端的 `npm` 和 `uvx` 包名。ID 和运行环境由后端决定。详见 [schema.go](internal/schema/schema.go)。

`rule`、`role`、`command` 使用 `source: "local"`，直接提交 `content`，省略 `target`。角色和指令可另填 `alias`。`plugin` 需要包含 `orca-plugin.json` 的本地目录。分发清单的 `extensions` 保存类型、名称、标识、调用名和受限的包内目录，正文作为独立文件传递。只有管理员可访问 `/builtins`。

打包器和安装器的 `GET /bootstrap` 返回 `ruleFileNames`，用于自动识别规则文件。安装器的 `hasTeamDocuments` 表示当前方案或个人扩展包含规则、角色或快捷指令。安装页还会检查所选 ZIP 及本机安装记录的 `extensions`。用户级分发由[完整助手目录](recipes/orca-agents.json)决定，独立于 `agents` 和网关选项。

`detectedState.documentSync` 按 `rule`、`role`、`command` 返回同步结果。`files` 包括已写入和内容相同的文件，`fallbacks` 是其中以技能提供的文件数，`skillNames` 将调用名映射到实际写入的技能名，`backups` 统计本次备份，`failed` 统计未完成项。共用文件仅计一次。安装记录里的 `extensionFiles` 保存摘要、备份批次和创建标记，检测接口不会返回这些恢复凭据。

## 外网打包

| 路由 | 请求和结果 |
| --- | --- |
| `GET /catalog`、`POST /catalog/sync` | 读取当前目录或强制刷新。返回 `{agents,syncedAt,warning}`。按 `available` 与可选的 `platforms` 判断当前平台能否打包 |
| `POST /catalog/recipe` | 管理员为未适配助手补充 `{id,package,command}`，返回新目录 |
| `DELETE /pack/pending` | 移除最近一次未完成任务的提示，保留缓存和断点 |
| `DELETE /cache` | 清理下载缓存、依赖缓存和断点，返回 `{cacheBytes}` |
| `POST /pack` | 提交 `{packType,targetOS,targetArch,outputDir,agentIds}`，返回异步任务 |

打包器的 `GET /bootstrap` 返回当前方案或分发版内置的 `defaultAgentIds`。分发时只带上当前方案的预选 ID。未指定时，界面使用目录中 `recommended` 为真的可用助手。选择目标系统后，打包器只提交该系统支持的助手。若预选全部不可用，需重新选择助手。用户在打包页临时调整勾选不会修改方案。

包类型为 `full`、`update-agents` 或 `update-ext`。桌面版提供 Windows amd64 和 darwin、linux 各自的 amd64、arm64 选项。服务端根据助手 ID 解析配方和当前扩展，客户端不能传入下载脚本。

未完成时 `GET /bootstrap` 可返回 `pendingPack`，包含打包参数、`agentNames` 和 `downloadedBytes`。客户端仅将原来的五项打包参数重新提交到 `POST /pack`。服务端根据当前发布摘要决定哪些文件可以继续下载。恢复信息独立于 SSE 事件，跨进程保留。打包和缓存操作使用同一文件锁。

## 内网安装

| 路由 | 请求和结果 |
| --- | --- |
| `POST /inspect` | 提交 `{zipPath,installDir}`，可留空一项。返回 `{manifest,detectedState,registeredOrca,desktopIssue}`，省略逐文件哈希表。检测到本机工作台时 `registeredOrca` 含 `version,upgradeAvailable,running`。工作台核验出错时 `desktopIssue` 会说明原因，仍可查看有效的离线包清单 |
| `POST /install` | 提交 `{zipPath,installDir,apiKey,gateway,model?}`。可选布尔字段 `useInstalledOrca`、`upgradeOrca`、`closeOrca`、`stopOrcaBackground`、`backupOrcaData` 默认关闭，`installOrcaTools`、`preferChat` 默认开启。返回异步任务 |
| `POST /plugin/review` | 提交 `{id,contentHash,approve}`。只处理当前安装记录中的插件。`approve: false` 重新检查，`true` 表示确认界面上展示的待授权插件。文件或权限变动后需重新确认。返回 `{detectedState}` |
| `POST /gateway` | 提交 `{installDir,gateway,apiKey,model?,onlyAgentIds?}`。已有安装时更新启动器和受支持的助手配置，尝试同步到本机 Orca，返回 `{detectedState}`。未安装时传空 `installDir` 和完整地址、密钥，返回 `{gateway,model,models,catalogReady,hasPendingService:true}`。均无需 ZIP |
| `POST /gateway/catalog` | 提交 `{installDir,onlyAgentIds?}`。空目录表示首次安装前已保存的账号。服务端用本机凭据查询并保存完整目录和默认值，已安装时同步助手及工作台，返回结构与 `POST /gateway` 相同。该接口不接受浏览器传入的模型列表、网关地址或密钥 |
| `POST /gateway/test` | 提交 `{installDir,gateway,apiKey,model?}`。未安装时 `installDir` 留空并提供地址和密钥。相同地址可沿用已保存的密钥。仅请求对应的 `GET /v1/models`，返回 `{message,models}` 或脱敏错误。该接口不写配置 |
| `POST /rollback` | 提交 `{installDir}`，返回异步任务 |
| `POST /launch` | 提交 `{installDir}`，启动当前安装对应的工作台。已运行时返回 `200 {"restartRequired":true}` 并保留原进程。用户确认后才可提交 `{installDir,restart:true}`，Windows 可同时传 `stopOrcaBackground:true`。启动成功可返回 `200 {"gatewaySync":"synced"}`，无同步任务时返回空对象 |

`detectedState` 在未安装时为 null。已装状态包含组件版本、安装时间、安装位置、网关、`canRollback` 和可选的 `warnings`。只有当前已安装目录会返回 `hasApiKey`、`hasLauncher`、`orcaRunning` 的实时检测结果，缺省为 false。响应不返回密钥或内部凭据引用。更新时留空沿用原有设置，更换网关时不会自动转发旧密钥。

安装器展示 ZIP 中的助手和版本。安装请求只读取上表中的字段，其他字段会被忽略。服务端按离线包清单安装全部助手。需要调整助手时，在外网打包器中勾选并重新生成 ZIP。

`detectedState.agents` 是历次安装后保留的组件清单，`serviceAgentIds` 记录此次安装涉及的助手。`allAgentSettings` 为真时，共享网关设置面向 Orca 的全部已知启动项。安装器也会检查所有原生配置模板。只有依赖模型名或完整列表的模板需要等待相应数据。`onlyAgentIds` 不限制这项共享设置，旧的局部配置仍按本机记录筛选。程序只为已安装的组件生成启动器。

地址和密钥填写完成后，安装页合并连续输入并自动提交 `POST /gateway`。首次安装前 `GET /bootstrap` 用 `hasPendingService` 告知是否已保存本机配置，`model` 表示已选模型。该密钥只在明确提供相同服务地址且目标未安装时用于首次安装。安装成功后清理临时凭据，失败或取消则保留。管理员预设和分发版均不包含个人服务配置。

`model` 是模型的完整标识，如 `dept/model-v2`。同一账号下，省略该字段会保留原选择，空字符串清除选择。服务端获取过目录后，非空默认值必须属于该目录。首次填完地址和密钥并按回车或离开输入区时，界面先保存再请求 `POST /gateway/catalog`。点击「获取模型」可刷新。启动、搜索及从已有列表切换默认模型均不请求网关。

`models` 与 `catalogReady` 位于已安装的 `detectedState` 或未安装时的 `bootstrap` 顶层。完整响应中 `data[].id` 按原值去重，去掉不安全的输入及明确只支持非聊天用途的条目。支持同一路径上的 `after` 和 `cursor` 分页，合计不超过 12 秒、16 页、4 MiB、8192 条原始记录和 1024 个可选模型。错误或残缺响应保留上一次目录。`catalogReady: true` 且 `models` 为空或省略表示成功获取了空目录。更换网关或密钥会清除该账号之前的列表及选择。未选且只有一项时自动选中。原默认值已下架时，当前刷新清除选择并提示重选。

`detectedState.nativeConfig` 反映本机助手文件的写入情况。`applied`、`skipped`、`needsModel`、`failed` 分别列出已应用、等待模型目录或缺少规则、需选模型和写入失败的助手名称。`catalogApplied` 列出已写入原生目录的助手，`catalogLimited` 列出仍可能显示自带模型或没有目录写入能力的助手。两者可重叠。`launchKey` 表示需由启动环境传入密钥，`requiresAccount` 表示仍需要助手自身的账号授权。`requiresHTTPS`、`incompatible`、`protocolLimited` 分别表示助手的地址安全要求、字段格式限制和网关未声明所需协议。`customLocation` 和 `recovery` 分别指出使用自定义目录和需要检查备份的助手，`backedUp` 表示本次有旧文件备份，`backupFailed` 和 `rebuilt` 分别标出备份失败和已备份后重建配置的助手。接口不会返回助手文件内容和内部记录。接口能力索引 `modelAPIs` 只用于本机存储，客户端不能指定。更换凭据会同时清除旧目录和协议索引。

`gatewaySync` 是最近一次同步本机 Orca 智能体启动设置的结果。`pending` 表示配置已保存在 OrcaBox，等待从安装器或启动器打开工作台。`synced` 表示已核对本机 Orca 中的配置。`failed` 表示保存成功，但不能确认设置已同步，重新打开时会重试。未配置服务或无可同步助手时此字段可以省略。连接测试不会触发写入。同步不代表每个模型都能调用成功。

`orcaRunning` 用于在保存或安装完成时提示用户。暂不重启时无需发出启动请求。启动时服务端会重新校验安装目录、读取配置并检测进程。若工作台已退出则直接启动。仅传 `restart:true` 时请求工作台正常退出，等待 30 秒仍未退出则返回错误。请求不接受进程 ID、程序路径、时间戳或命令行。

Windows 首页和安装完成页在用户确认风险后才同时提交 `restart:true` 和 `stopOrcaBackground:true`。该授权仅适用于这一次重启，其他平台或缺少 `restart:true` 时拒绝。先请求正常关闭窗口，等待退出和保存。只有已验证签名和路径、属于当前用户和会话、在确认前已经启动且无可见窗口、最小化窗口或保存提示的唯一工作台主进程才可被强制结束。独立 CLI、终端服务及 Electron 子进程不作为重启目标。确认旧工作台退出后只启动一次，再复查新进程。配置同步结果由 `gatewaySync` 单独反映。

`useInstalledOrca: true` 可省略 `installDir`，由服务端选择原助手目录或默认工具目录。提交不一致的目录会拒绝。此模式重新核验已注册工作台。首次接入支持 `full`、`update-agents`。`update-ext` 仍需已安装记录。

当 `registeredOrca.upgradeAvailable` 为真时，安装页自动发送 `upgradeOrca: true`。页面不提供单独开关，额外备份、安装 CLI 与内置技能及默认图形聊天使用后端默认值。若本机工作台运行中，须经用户确认再发送 `closeOrca: true`。`backupOrcaData: true` 表示额外备份个人数据，备份失败将阻止升级。两项都只允许与 `upgradeOrca: true` 同时使用。验证包内安装程序后，在原路径执行官方更新并重新校验工作台，然后才切换助手。只更新助手时仍校验包内工作台文件，不会保存第二份安装程序。

Windows 安装页会在确认框中提示保存工作和强制结束后台进程的风险。经确认才同时提交 `closeOrca: true` 和 `stopOrcaBackground: true`。仅传 `closeOrca` 只会请求正常退出。首次提交的后台停止授权仅适用于本次原位升级的第一次检查，必须同时允许正常退出。安装器会先核验本机注册、签名、安装位置和包内更新程序。处理范围限于当前用户、同一会话、完整程序路径匹配且在授权前已启动的工作台进程。仍有窗口、保存提示、CLI 或其他登录会话占用时不会强制停止。安装和暂停接口均不允许客户端指定要结束的进程、命令或时间戳。

`reusedOrcaVersion` 是实际沿用或升级后的本机版本，`orca.version` 是离线包版本。升级必须由本次安装显式请求，部署前会检查运行状态和签名。`orcaUpgradedFrom` 和 `orcaBackupDir` 记录最近一次额外备份对应的旧版本与位置。组件回滚保留当前服务地址、密钥引用和同步状态，不会重放外部升级。已配置图形聊天时 `chatDefaultConfigured` 为 true。独立启动器 `OrcaBox-Start` 也会先请求用户确认，遵循相同的重启规则。

## 异步任务

打包、安装和回滚返回 `{taskId}`。使用 `GET /tasks/{id}/events` 订阅 SSE。每条消息含 `kind,percent,message,logLine,status,outputPath`。运行状态为 `running`，等待用户操作时为 `waiting`。仅在终态 `done`、`error` 或 `cancelled` 关闭 EventSource 并刷新 bootstrap。服务端保留最近 12 项任务及每项最后 512 条事件，支持按 Last-Event-ID 重连。数据不跨进程保留。

Windows 原位升级前，若 Orca 仍占用目标程序或进程状态无法核实，安装任务可发出 `waiting` 事件，附带一次性 `retryId`。向 `POST /tasks/{id}/retry` 提交 `{"retryId":"当前等待标识"}` 只会重新检查。仅在本次事件包含 `canStopOrca: true` 且用户明确选择结束后台进程时，可额外提交 `stopOrcaBackground: true`。恢复时重新核实进程、文件和窗口状态，仅处理该提示出现前已启动的目标进程。成功返回 `{}`，继续订阅原事件流。重复、过期或未经允许的停止请求返回 HTTP 409。授权一次有效，不会保存到离线包、用户设置或回滚快照。

每次等待最长 30 分钟。展开前的等待只重新检测占用。已经展开时由同一任务保留临时目录和安装锁，继续时会复查源文件、临时目录变化及工作台升级条件，不重新解压整包。取消、超时或检测到文件变化会终止本次安装。新任务仍需独立校验。

`POST /tasks/{id}/cancel` 请求取消。进入原位升级或文件切换阶段后，运行事件带有 `committing:true`，取消请求返回 HTTP 409。请继续订阅直至提交或恢复结束。每实例同时只接受一个写入任务，冲突返回 HTTP 409。
