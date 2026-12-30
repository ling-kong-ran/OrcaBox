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
| `PUT /presets` | 提交 `{activeId,presets}`，每个方案含 `id,name,gateway,extraIds`。返回更新后的管理员配置 |
| `POST /builtins`、`POST /user-extras` | 提交扩展，返回更新后的 bootstrap。新增内置项会自动加入当前方案 |
| `DELETE /builtins`、`DELETE /user-extras` | 提交 `{id}`，返回更新后的 bootstrap。移除内置项时同步清理预设中的引用 |
| `POST /distribute` | 管理员提交 `{outputDir}`，返回 `{outputPath}`。带签名的 Windows 程序导出为 `-User.zip`，解压后应将原样保留的 `-User.exe` 与 `builtin.orcabox` 放在同一目录 |
| `POST /system/pick-folder`、`POST /system/pick-zip` | 可提交 `{requestId}`，使用 32 位十六进制随机标识。返回 `{path}`，取消时为空字符串。ZIP 选择仅用于安装端 |
| `POST /system/cancel-pick` | 提交 `{requestId}`，只取消对应的原生选择窗口。浏览器也会中止原取值请求 |
| `POST /system/open-folder` | 提交 `{path}`，可以是目录或文件 |

扩展请求含 `kind`、`name`、`source`、`target` 和选填的 `description`、`entry`、`args`。技能使用 `skill/local` 和含 SKILL.md 的绝对目录。工具使用 `mcp`，来源可以是本地目录与相对入口、HTTP 服务，或外网端的 `npm` 和 `uvx` 包名。ID 和运行环境由后端决定。持久化结构见 [settings.go](internal/schema/settings.go)。

## 外网打包

| 路由 | 请求和结果 |
| --- | --- |
| `GET /catalog`、`POST /catalog/sync` | 读取当前目录或强制刷新。返回 `{agents,syncedAt,warning}`。按 `available` 与可选的 `platforms` 判断当前平台能否打包 |
| `POST /catalog/recipe` | 管理员为未适配助手补充 `{id,package,command}`，返回新目录 |
| `DELETE /pack/pending` | 移除最近一次未完成任务的提示，保留缓存和断点 |
| `DELETE /cache` | 清理下载缓存、依赖缓存和断点，返回 `{cacheBytes}` |
| `POST /pack` | 提交 `{packType,targetOS,targetArch,outputDir,agentIds}`，返回异步任务 |

包类型为 `full`、`update-agents` 或 `update-ext`。桌面版提供 Windows amd64 和 darwin、linux 各自的 amd64、arm64 选项。服务端根据助手 ID 解析配方和当前扩展，客户端不能传入下载脚本。

未完成时 `GET /bootstrap` 可返回 `pendingPack`，包含打包参数、`agentNames` 和 `downloadedBytes`。客户端仅将原来的五项打包参数重新提交到 `POST /pack`。服务端根据当前发布摘要决定哪些文件可以继续下载。恢复信息独立于 SSE 事件，跨进程保留。打包和缓存操作使用同一文件锁。

## 内网安装

| 路由 | 请求和结果 |
| --- | --- |
| `POST /inspect` | 提交 `{zipPath,installDir}`，可留空一项。返回 `{manifest,detectedState,registeredOrca}`，省略逐文件哈希表。检测到本机工作台时 `registeredOrca` 含 `version,upgradeAvailable,running` |
| `POST /install` | 提交 `{zipPath,installDir,apiKey,gateway}`。可选布尔字段 `useInstalledOrca`、`upgradeOrca`、`closeOrca`、`backupOrcaData` 默认关闭，`installOrcaTools`、`preferChat` 默认开启。返回异步任务 |
| `POST /gateway` | 提交 `{installDir,gateway,apiKey}`。已有安装时更新当前安装的启动器，尝试同步到本机 Orca，返回 `{detectedState}`。未安装时传空 `installDir` 和完整地址、密钥，返回 `{gateway,hasPendingService:true}`。均无需 ZIP |
| `POST /gateway/test` | 提交 `{installDir,gateway,apiKey}`。未安装时 `installDir` 留空并提供地址和密钥。已保存的相同地址可留空密钥。仅请求对应的 `GET /v1/models`，返回 `{message}` 或脱敏错误，接口本身不写配置 |
| `POST /rollback` | 提交 `{installDir}`，返回异步任务 |
| `POST /launch` | 提交 `{installDir}`，启动当前安装对应的工作台。已运行时返回 `200 {"restartRequired":true}` 并保留原进程。用户确认后才可提交 `{installDir,restart:true}`。启动成功可返回 `200 {"gatewaySync":"synced"}`，无同步任务时返回空对象 |

`detectedState` 在未安装时为 null。已装状态包含组件版本、安装时间、安装位置、网关、`canRollback` 和可选的 `warnings`。只有当前已安装目录会返回 `hasApiKey`、`hasLauncher`、`orcaRunning` 的实时检测结果，缺省为 false。响应不返回密钥或内部凭据引用。更新时留空沿用原有设置，更换网关时不会自动转发旧密钥。

地址和密钥填写完成后，安装页合并连续输入并自动提交 `POST /gateway`。首次安装前 `GET /bootstrap` 用 `hasPendingService` 告知是否已保存本机配置。该密钥只在明确提供相同服务地址且目标未安装时用于首次安装。安装成功后清理临时凭据，失败或取消则保留。管理员预设和分发版均不包含个人服务配置。

`gatewaySync` 是最近一次同步本机 Orca 智能体启动设置的结果。`pending` 表示配置已保存在 OrcaBox，等待从安装器或启动器打开工作台。`synced` 表示已核对本机 Orca 中的配置。`failed` 表示保存成功，但不能确认设置已同步，重新打开时会重试。未配置服务或无可同步助手时此字段可以省略。连接测试不会触发写入。同步不代表每个模型都能调用成功。

`orcaRunning` 用于在保存或安装完成时提示用户。暂不重启时无需发出启动请求。启动时服务端会重新校验安装目录、读取配置并检测进程。已确认的重启仅请求对应工作台正常退出，等待退出超时（30 秒）会返回错误，不强制关闭或再启动。若工作台已退出则直接启动。请求不接受进程 ID、程序路径或命令行。

`useInstalledOrca: true` 可省略 `installDir`，由服务端选择原助手目录或默认工具目录。提交不一致的目录会拒绝。此模式重新核验已注册工作台。首次接入支持 `full`、`update-agents`。`update-ext` 仍需已安装记录。

当 `registeredOrca.upgradeAvailable` 为真时，安装页自动发送 `upgradeOrca: true`。页面不提供单独开关，额外备份、安装 CLI 与内置技能及默认图形聊天使用后端默认值。若本机工作台运行中，须经用户确认再发送 `closeOrca: true`。`backupOrcaData: true` 表示额外备份个人数据，备份失败将阻止升级。两项都只允许与 `upgradeOrca: true` 同时使用。验证包内安装程序后，在原路径执行官方更新并重新校验工作台，然后才切换助手。只更新助手时仍校验包内工作台文件，不会保存第二份安装程序。

`reusedOrcaVersion` 是实际沿用或升级后的本机版本，`orca.version` 是离线包版本。升级必须由本次安装显式请求，部署前会检查运行状态和签名。`orcaUpgradedFrom` 和 `orcaBackupDir` 记录最近一次额外备份对应的旧版本与位置。组件回滚保留当前服务地址、密钥引用和同步状态，不会重放外部升级。已配置图形聊天时 `chatDefaultConfigured` 为 true。启动器不会强制退出正在运行的工作台。

## 异步任务

打包、安装和回滚返回 `{taskId}`。使用 `GET /tasks/{id}/events` 订阅 SSE。每条消息含 `kind,percent,message,logLine,status,outputPath`。运行状态为 `running`，等待用户操作时为 `waiting`。仅在终态 `done`、`error` 或 `cancelled` 关闭 EventSource 并刷新 bootstrap。服务端保留最近 12 项任务及每项最后 512 条事件，支持按 Last-Event-ID 重连。数据不跨进程保留。

Windows 原位升级前，若 Orca 仍占用目标程序或进程状态无法核实，安装任务可发出 `waiting` 事件，附带一次性 `retryId`。处理占用后向 `POST /tasks/{id}/retry` 提交 `{"retryId":"当前等待标识"}`。成功返回 `{}`，继续订阅原事件流。重复或过期请求返回 HTTP 409。该接口不接受安装参数、密钥或退出授权，也不会强制结束进程。

每次等待最长 30 分钟。展开前的等待只重新检测占用。已经展开时由同一任务保留临时目录和安装锁，继续时会复查源文件、临时目录变化及工作台升级条件，不重新解压整包。取消、超时或检测到文件变化会终止本次安装。新任务仍需独立校验。

`POST /tasks/{id}/cancel` 请求取消。安装进入文件切换阶段后会先完成提交或恢复。每实例同时只接受一个写入任务，冲突返回 HTTP 409。
