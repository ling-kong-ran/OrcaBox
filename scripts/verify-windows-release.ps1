# Run with PowerShell 7 on a Windows runner. Only the signing job supplies
# SignedDirectory. Source executables must already match the release manifest.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $Tag,
    [Parameter(Mandatory)][string] $Directory,
    [string] $SignedDirectory
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Assert-OrcaBoxSignatureOnly([byte[]] $Before, [byte[]] $After) {
    # Our linker pads each complete image to a multiple of 8 bytes. Only the
    # PE checksum, certificate directory and appended signature may differ.
    $stream = [IO.MemoryStream]::new($after, $false)
    $reader = [System.Reflection.PortableExecutable.PEReader]::new($stream)
    try {
        $header = $reader.PEHeaders
        $cert = $header.PEHeader.CertificateTableDirectory
        if ($header.PEHeader.Magic -ne 'PE32Plus' -or
            $cert.RelativeVirtualAddress -ne $before.Length -or
            $cert.Size -lt 8 -or $cert.Size + $before.Length -ne $after.Length) {
            throw 'Unexpected PE certificate boundary.'
        }
        $offset = $header.PEHeaderStartOffset
        $checksum = $offset + 64
        $certificateDirectory = $offset + 112 + 4 * 8
        [Array]::Copy($before, $checksum, $after, $checksum, 4)
        [Array]::Copy($before, $certificateDirectory, $after, $certificateDirectory, 8)
        [Array]::Resize[byte]([ref]$after, $before.Length)
        if (-not [Linq.Enumerable]::SequenceEqual[byte]($before, $after)) {
            throw 'The signed program differs from the tested program.'
        }
    } finally {
        $reader.Dispose()
        $stream.Dispose()
    }
}

function Assert-OrcaBoxPublisher([string] $Path) {
    $auth = Get-AuthenticodeSignature -LiteralPath $Path
    if ($auth.Status -ne 'Valid' -or $auth.SignatureType -ne 'Authenticode' -or
        $null -eq $auth.SignerCertificate -or $null -eq $auth.TimeStamperCertificate -or
        $auth.SignerCertificate.GetNameInfo('SimpleName', $false) -cne 'SignPath Foundation') {
        throw "Invalid, unexpected or untimestamped Authenticode signature on $Path."
    }
}

if ($Tag -cnotmatch '^v(\d+)\.(\d+)\.(\d+)(?:[.+-][A-Za-z0-9._-]+)?$') {
    throw 'Expected a release tag.'
}
$version = '{0}.{1}.{2}.0' -f [uint16]$Matches[1], [uint16]$Matches[2], [uint16]$Matches[3]
$names = @('OrcaBox-Packer-windows-amd64.exe', 'OrcaBox-Installer-windows-amd64.exe')
$manifest = Get-Content -LiteralPath (Join-Path $Directory 'SHA256SUMS.txt')
if ($SignedDirectory) {
    $entries = @(Get-ChildItem -LiteralPath $SignedDirectory -Force)
    if ($entries.Count -ne 2 -or (Compare-Object $names $entries.Name -CaseSensitive)) {
        throw 'SignPath must return exactly the two OrcaBox programs.'
    }
}
foreach ($name in $names) {
    $source = Get-Item -LiteralPath (Join-Path $Directory $name)
    $hash = (Get-FileHash -LiteralPath $source.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($manifest -cnotcontains "$hash  $name") {
        throw "Unexpected build checksum for $name."
    }
    $candidate = $source
    if ($SignedDirectory) {
        $candidate = Get-Item -LiteralPath (Join-Path $SignedDirectory $name)
        if ($candidate.PSIsContainer -or ($candidate.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Expected a regular file for $name."
        }
        Assert-OrcaBoxPublisher $candidate.FullName
        Assert-OrcaBoxSignatureOnly ([IO.File]::ReadAllBytes($source.FullName)) ([IO.File]::ReadAllBytes($candidate.FullName))
    } elseif ((Get-AuthenticodeSignature -LiteralPath $source.FullName).Status -ne 'NotSigned') {
        throw "Expected an unsigned build input for $name."
    }
    $info = $candidate.VersionInfo
    if ($info.ProductName -cne 'OrcaBox' -or $info.OriginalFilename -cne $name -or
        $info.ProductVersion -cne $version -or $info.FileVersion -cne $version -or
        $info.FileDescription -cne ($name.Replace('-windows-amd64.exe', '') + ' ' + $Tag)) {
        throw "Unexpected Windows version resources in $name."
    }
    Write-Host "Verified $name ($version)"
}
if ($env:GITHUB_OUTPUT) {
    Add-Content -LiteralPath $env:GITHUB_OUTPUT -Value "version=$version" -Encoding utf8
}
