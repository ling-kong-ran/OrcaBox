# OrcaBox 的 SignPath 申请与启用指南

这份材料供维护者填写 [SignPath Foundation 申请表](https://signpath.org/apply)。项目使用 [MIT 许可证](../LICENSE)。签名范围只包括本仓库从源码构建的两款 Windows x64 程序。申请前请核对[基金会条件](https://signpath.org/terms)、[签名政策](code-signing.md)、[隐私说明](privacy.md)和[卸载指南](uninstall.md)。

## 申请表草稿

| 字段 | 建议填写 |
| --- | --- |
| Project Name | OrcaBox |
| Repository URL | https://github.com/ling-kong-ran/OrcaBox |
| Homepage URL | https://github.com/ling-kong-ran/OrcaBox |
| Download URL | https://github.com/ling-kong-ran/OrcaBox/releases/latest |
| Privacy Policy URL | https://github.com/ling-kong-ran/OrcaBox/blob/main/docs/privacy.md |
| Wikipedia URL | 留空 |
| Category | Developer Tools |
| Maintainer Type | Individual maintainer(s) |
| Build System | GitHub Actions |

**Tagline**

OrcaBox helps teams prepare offline installation bundles for Orca and AI coding assistants on Windows, macOS and Linux.

**Description**

OrcaBox is an MIT-licensed pair of Go applications. On a connected computer, the packer retrieves selected components from their upstream sources and prepares a portable bundle. On the target computer, the installer checks the bundled files, installs or updates the selected components and configures Orca for a user-specified model service. We seek Windows Authenticode signing only for the two executables built from the OrcaBox repository. Third-party software, offline bundles, personal credentials and administrator presets are excluded from signing requests.

**Reputation**

OrcaBox is a newly released, independently maintained project. The public release history and build logs document its development and platform testing. The initial release was tested on five GitHub-hosted platforms. We do not yet have independent adoption figures. GitHub asset download counts can include our own verification downloads.

- Release history — https://github.com/ling-kong-ran/OrcaBox/releases
- Initial release build and test record — https://github.com/ling-kong-ran/OrcaBox/actions/runs/52591340463
- Public release metadata and download counts — https://api.github.com/repos/ling-kong-ran/OrcaBox/releases
- Source history — https://github.com/ling-kong-ran/OrcaBox/commits/main/

**维护者补充**

新项目的外部口碑证据有限，构建记录只能证明发布与测试情况。提交前请尽量补充可公开核实的第三方使用记录、评测或社区讨论。基金会会审核项目信誉与控制权，是否获批由基金会决定。

请在官网填写真实姓名、联系邮箱、适用的公司信息及实际获知途径。自行阅读条款并决定是否同意处理个人信息和订阅邮件。不要将个人信息、令牌或签名凭据提交到仓库。

## 获批后的设置

1. 确认所有成员在 GitHub 与 SignPath 开启多因素认证，更新签名政策中的成员及角色。外部贡献由维护者审查。正式签名必须由授权人员在 SignPath 逐次批准。
2. 按 [GitHub 集成指南](https://docs.signpath.io/trusted-build-systems/github) 将 GitHub.com 添加到 SignPath 组织的可信构建系统并关联项目。为本仓库安装 SignPath GitHub App，启用构建来源验证。保留 GitHub 托管的运行器。
3. 在 SignPath 项目中导入[文件规则](../.signpath/artifact-configuration.xml)，关联要求人工批准的正式签名策略。只接收 ZIP 根目录中的两个指定 EXE，核对原始文件名、产品名及版本。工作流将 `v0.1.1` 这样的标签转换为 `0.1.1.0`，以 `version` 参数传入。
4. 在 GitHub 仓库创建 `signpath` 环境，限制到受信任的默认分支和发行标签。按下表配置环境，使用仅能提交签名请求的机器人令牌，审批权限交给维护者。核对签名策略、审批人和项目状态后，再打开仓库级开关。
5. 更新公开政策中的项目状态和署名。首次签名使用新版本号，保留所有历史版本文件。审批时逐项核对仓库、提交、构建记录、版本和两个文件。拒绝或超时会停止发布。

| GitHub 配置位置 | 名称 | 用途 |
| --- | --- | --- |
| 环境 Secret | `SIGNPATH_API_TOKEN` | 仅允许提交请求的机器人令牌 |
| 环境 Variable | `SIGNPATH_ORGANIZATION_ID` | SignPath 组织 ID |
| 环境 Variable | `SIGNPATH_PROJECT_SLUG` | 项目标识 |
| 环境 Variable | `SIGNPATH_SIGNING_POLICY_SLUG` | 正式签名策略标识 |
| 环境 Variable | `SIGNPATH_ARTIFACT_CONFIGURATION_SLUG` | 上述文件规则标识 |
| 仓库 Variable | `SIGNPATH_ENABLED` | 最后设为 `true`。留空或 `false` 时跳过签名，其他值会终止发布 |

## 验证和发布

在仓库根目录使用 PowerShell 7 可本地核对程序、文件清单、版本资源、文件规则和错误拒绝逻辑。此测试不会请求证书或修改系统信任设置。

```powershell
go run ./scripts/build.go --all --version v0.1.1 --out dist/v0.1.1
./scripts/test-windows-release.ps1 -Tag v0.1.1 -Directory dist/v0.1.1
```

[发布工作流](../.github/workflows/release.yml) 的 `verify_only` 模式只构建并测试，不创建标签、不提交签名、不发布。下面的版本号是示例。

```sh
gh workflow run release.yml --ref main -f tag=v0.1.2 -f verify_only=true
```

正式发布可在默认分支手动运行同一工作流，指定新标签并保持 `verify_only` 关闭，也可以推送新的版本标签。二者选一。签名启用后，工作流会等待审批最多 60 分钟，验证发布者、时间戳和程序内容，再用最终文件生成校验清单。缺少配置、签名失败或校验不通过时不会退回普通发布。首次正式签名还需用获批的项目完成端到端验证。

Windows 管理员从带证书的程序导出分发版时，预设写入独立的 `builtin.orcabox`，与原样保留的程序一起打成 ZIP。数字签名只覆盖 EXE。
