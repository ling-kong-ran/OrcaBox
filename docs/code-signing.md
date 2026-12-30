# Code signing policy

OrcaBox is maintained by [ling-kong-ran](https://github.com/ling-kong-ran) under the [MIT License](../LICENSE).

**Current status.** Versions [v0.1.0](https://github.com/ling-kong-ran/OrcaBox/releases/tag/v0.1.0) and [v0.1.1](https://github.com/ling-kong-ran/OrcaBox/releases/tag/v0.1.1) do not carry a Windows publisher signature. The SignPath integration is ready for review. The project has yet to apply to the Foundation.

**适用范围**　请从 [GitHub Releases](https://github.com/ling-kong-ran/OrcaBox/releases) 获取发布文件。v0.1.0 和 v0.1.1 的 Windows 程序尚未使用发布者证书签名。项目已准备 SignPath 接入，正式签名需先申请并通过审核。

## Signing and release process

For future releases **signed under the Foundation program**, the attribution will be “Free code signing provided by [SignPath.io](https://about.signpath.io/), certificate by [SignPath Foundation](https://signpath.org/)”.

- The [release workflow](../.github/workflows/release.yml) builds from the public repository on GitHub-hosted runners. Both applications must pass startup checks, Go tests and static analysis on all five target platforms.
- Only the two project-built Windows executables, `OrcaBox-Packer-windows-amd64.exe` and `OrcaBox-Installer-windows-amd64.exe`, are eligible. The [artifact configuration](../.signpath/artifact-configuration.xml) restricts filenames, product name and versions.
- Signing requires a manual release decision by an authorized approver in SignPath. Once enabled, missing credentials, a refused or expired request, or failed verification blocks publication. The workflow checks the Authenticode publisher, timestamp and correspondence with the tested programs before generating final checksums.
- An EXE signature does not cover a separate `builtin.orcabox`, administrator presets, an offline ZIP, extensions or third-party software such as Orca or agent CLIs. Only use bundles from a trusted source. macOS notarization and Linux distribution signatures are outside this policy.

## Roles

| Responsibility | Maintainer |
| --- | --- |
| Source author and committer | [ling-kong-ran](https://github.com/ling-kong-ran) |
| Review of external contributions and build changes | [ling-kong-ran](https://github.com/ling-kong-ran) |
| Approval of production signing requests once onboarded | [ling-kong-ran](https://github.com/ling-kong-ran) |

Contributions from outside the maintainer group require review. Access to the source repository and signing service requires multi-factor authentication for team members. Approvers must review the repository, commit, build and requested files for each signing request.

## Verify a download

Compare the selected program with its entry in the release's `SHA256SUMS.txt`. A digest can detect file changes. It does not identify the publisher. On Windows, use the file properties or run the following against the downloaded installer.

```powershell
Get-FileHash -Algorithm SHA256 .\OrcaBox-Installer-windows-amd64.exe
Get-AuthenticodeSignature .\OrcaBox-Installer-windows-amd64.exe |
    Select-Object Status, SignerCertificate, TimeStamperCertificate
```

For a release described as Foundation-signed, expect status `Valid`, a signer named `SignPath Foundation` and a timestamp. Do not install a file whose status differs from its release description.

## Privacy and system changes

The packer refreshes its supported-agent catalog and fetches selected components from third parties. The installer runs local tools and can update Orca, user PATH entries, agent settings and plugin registrations. It saves supplied service credentials locally. The [privacy notice](privacy.md) explains the requests, local storage and third-party services. The [uninstallation guide](uninstall.md) covers removal and preservation of user data.

[隐私说明](privacy.md) · [卸载指南](uninstall.md) · [维护者接入指南](signpath.md) · [SignPath Foundation conditions](https://signpath.org/terms)
