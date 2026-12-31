# Windows 内网安装时的本机核验

打开安装器或选择离线包时，OrcaBox 会检查系统中已登记的 Orca。即使 ZIP 在另一台电脑上可以使用，两台电脑的程序文件、安装记录和证书库也可能不同。

如果安装器显示工作台核验提示，仍可以查看离线包清单。根据提示处理后，点击「重新检查 Orca」。这一步不会自动开始安装。

| 页面提示 | 建议处理 |
| --- | --- |
| 证书链无法在本机验证 | 先确认正在运行新版内网安装器。使用管理员分发版时，请管理员用新版重新生成分发版应用。若仍失败，请提供提示中的文件名称和错误码，由管理员核对签名和时间戳证书。 |
| 证书不在有效期内 | 检查电脑日期、时间和时区。时间无误时请管理员核对签名及其时间戳。 |
| 签名缺失、文件损坏或已被 Windows 拒绝 | 暂停使用该文件，联系管理员核验官方来源和安全策略。 |
| 安装记录与版本不一致、文件缺失、无法读取 | 请管理员检查原有工作台的安装位置、文件完整性和当前账户的权限。 |

不需要提供 API 密钥或用户目录。核验工作台不会查询模型网关。填写服务地址和密钥后，查询可用模型会访问指定的服务地址。

更新所有用户共用的 Orca 或 Windows 要求提升权限时，安装器会向 Windows 请求授权。先确认提示中的程序和发布者。取消授权会停止这次更新。用户的密钥和助手配置始终由当前用户写入。

## 旧版安装记录

[官方 v1.4.184 安装包](https://github.com/stablyai/orca/releases/tag/v1.4.184)的已签名 `resources\bin\orca.exe` 没有公司的产品描述，版本为 `0.0.0.0`。此类启动器必须符合预期的文件标识和发布证书，再从已签名的 `Orca.exe` 核对完整版本。新版启动器自带版本时以它为准。

该版的内嵌卸载器没有单独签名。只有内容与已核验的官方安装包中提取的卸载器完全一致、版本和安装路径也匹配时，才允许将它用于原位更新。用于复查的 SHA-256 如下。

| 官方文件 | SHA-256 |
| --- | --- |
| `orca-windows-setup-1.4.184.exe` | `7765f7f085d04b7fe662ec664825fedd81427dd586023f945182a46e0a0cf5be` |
| `Uninstall Orca.exe` | `f807c9f8a5f9574c6a030ec020ac2ae2ad72872e79ee422e9ce4a51b4fba815f` |

## 维护说明

普通验证使用 Windows Authenticode 和 [仅使用缓存的 URL 检索选项](https://learn.microsoft.com/windows/win32/api/wintrust/ns-wintrust-wintrust_data)。只有 Windows 返回 `CERT_E_UNTRUSTEDROOT` 或 `CERT_E_CHAINING` 时，才会用[独立信任根](https://learn.microsoft.com/windows/win32/api/wincrypt/ns-wincrypt-cert_chain_engine_config)再次调用 [WinVerifyTrust](https://learn.microsoft.com/windows/win32/api/wintrust/nf-wintrust-winverifytrust)。Windows 必须验证文件和签名，并通过[代码签名与时间戳链策略](https://learn.microsoft.com/windows/win32/api/wincrypt/nf-wincrypt-certverifycertificatechainpolicy)。显式拒信、撤销、签名丢失、摘要不符等错误不会触发第二条路径。断网时无法获得最新的在线吊销信息。

独立证书库仅存在于本次验证的内存中。[orca-roots.crt](../internal/installer/orca-roots.crt) 保存 [GlobalSign](https://support.globalsign.com/ca-certificates/globalsign-root-certificates) Code Signing Root R45、[DigiCert](https://knowledge.digicert.com/general-information/digicert-trusted-root-authority-certificates) Trusted Root G4 和 Assured ID Root CA 的公开证书。安装器不会从离线包、用户输入或网络添加信任根。

[trust_windows.go](../internal/installer/trust_windows.go) 还要求签名证书的 SHA-256 指纹与已核验的发布证书一致。Orca 更换签名证书时，先在受信任的 Windows 环境中核对官方发布物、签名证书和时间戳链，再评估新的指纹。常规 Windows 验证通过的版本不依赖此指纹。

维护者可将 `ORCABOX_TEST_ORCA` 指向已安装的 `resources\bin\orca.exe`，将 `ORCABOX_FULL_ZIP` 指向完整离线包，再运行以下只读核验与隔离安装测试。它们不会启动工作台或执行包内程序。

```powershell
go test -count=1 -v ./internal/installer -run 'OfflineOrcaTrust|OnlyMissingChain|RegisteredUpgradeSignatures|LocalOrcaRegistration'
go test -count=1 -v ./integration -run 'FullRoundTrip'
```
