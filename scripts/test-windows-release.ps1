# Validate the production checks against the actual unsigned binaries.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $Tag,
    [Parameter(Mandatory)][string] $Directory
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/verify-windows-release.ps1" -Tag $Tag -Directory $Directory

[xml]$config = Get-Content -LiteralPath "$PSScriptRoot/../.signpath/artifact-configuration.xml" -Raw
$root = $config.'artifact-configuration'
$programs = $root.'zip-file'.'pe-file'
if ($root.NamespaceURI -cne 'http://signpath.io/artifact-configuration/v1' -or
    $root.parameters.parameter.name -cne 'version' -or $root.parameters.parameter.required -cne 'true' -or
    $programs.Count -ne 2 -or (Compare-Object $names $programs.path -CaseSensitive)) {
    throw 'The SignPath configuration and the release file list disagree.'
}
foreach ($program in $programs) {
    if ($program.'product-name' -cne 'OrcaBox' -or $program.'original-filename' -cne $program.path -or
        $program.'product-version' -cne '${version}' -or $program.'file-version' -cne '${version}' -or
        $program.ChildNodes.Count -ne 1 -or $program.FirstChild.LocalName -cne 'authenticode-sign') {
        throw 'Missing or incorrect SignPath PE restrictions.'
    }
}

function Assert-OrcaBoxRejected([scriptblock] $Case, [string] $Reason) {
    try { & $Case } catch {
        if ($_.Exception.Message.Contains($Reason)) { return }
        throw
    }
    throw "Missing rejection for $Reason"
}

foreach ($name in $names) {
    $exe = (Get-Item -LiteralPath (Join-Path $Directory $name)).FullName
    Assert-OrcaBoxRejected { Assert-OrcaBoxPublisher $exe } 'Authenticode signature'
    $original = [IO.File]::ReadAllBytes($exe)
    Assert-OrcaBoxRejected { Assert-OrcaBoxSignatureOnly $original $original } 'certificate boundary'
    # Simulate the PE layout changes in memory only. No signature or trust
    # store is created. The separate publisher check above must still reject.
    $layout = [byte[]]::new($original.Length + 16)
    $original.CopyTo($layout, 0)
    $offset = [BitConverter]::ToInt32($original, 60) + 24
    [BitConverter]::GetBytes(1234).CopyTo($layout, $offset + 64)
    [BitConverter]::GetBytes($original.Length).CopyTo($layout, $offset + 144)
    [BitConverter]::GetBytes(16).CopyTo($layout, $offset + 148)
    Assert-OrcaBoxSignatureOnly $original ($layout.Clone())
    $layout[4096] = $layout[4096] -bxor 1
    Assert-OrcaBoxRejected { Assert-OrcaBoxSignatureOnly $original $layout } 'differs from the tested program'
}
Write-Host 'SignPath configuration, release metadata and rejection checks passed.'
