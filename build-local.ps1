<#
.SYNOPSIS
Build an isolated Windows demo, or refresh the shared normal build with -Dev.
.DESCRIPTION
Uses the checked-in frontend/dist. Run npm.cmd run build in frontend first
when testing changed UI source. Only -Dev writes the stable executable.
Neither mode launches Troth or changes the user's launcher preferences.
#>
[CmdletBinding()]
param([switch]$Dev)

$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    $go = if (Get-Command go.exe -ErrorAction SilentlyContinue) { 'go.exe' } else { '.\.tools\go\bin\go.exe' }
    $options = @('build', '-tags', 'production', '-ldflags', '-H=windowsgui')
    if ($Dev) {
        $directory = New-Item -Path 'dist/dev' -ItemType Directory -Force
    } else {
        $id = [Guid]::NewGuid().ToString('N').Substring(0, 16)
        $directory = New-Item -Path "dist/agents/$id" -ItemType Directory
        # A Go overlay keeps the demo entry point out of normal builds.
        # Both the desktop and its editor/mcp subcommands use the same slot.
        $entry = @'
package main

import (
    "os"
    "path/filepath"
    "troth/internal/platform"
)

func init() {
    instanceName = "troth-qa-INSTANCE"
    defaultFolders = func(string) (platform.Folders, error) {
        exe, err := os.Executable()
        if err != nil {
            return platform.Folders{}, err
        }
        dir := filepath.Dir(exe)
        return platform.Folders{Config: filepath.Join(dir, "config"), Logs: filepath.Join(dir, "logs")}, nil
    }
    // Keep subcommands first. Always force demo mode, even with extra flags.
    prefix := 1
    if len(os.Args) > 1 && (os.Args[1] == "editor" || os.Args[1] == "mcp") {
        prefix++
    }
    for _, a := range os.Args[prefix:] {
        if a != "--demo" && a != "-demo" {
            panic("isolated demo only accepts editor, mcp or --demo")
        }
    }
    os.Args = append(os.Args[:prefix], "--demo")
}
'@
        $entryPath = Join-Path $directory.FullName 'demo.go.txt'
        $overlayPath = Join-Path $directory.FullName 'overlay.json'
        $utf8 = [Text.UTF8Encoding]::new($false)
        [IO.File]::WriteAllText($entryPath, $entry.Replace('INSTANCE', $id), $utf8)
        $overlay = @{ Replace = @{ 'cmd/troth/agent_demo.go' = $entryPath } }
        [IO.File]::WriteAllText($overlayPath, ($overlay | ConvertTo-Json -Compress), $utf8)
        $options += @('-overlay', $overlayPath)
    }
    $exe = Join-Path $directory.FullName 'troth.exe'
    & $go @options -o $exe ./cmd/troth
    if ($LASTEXITCODE -ne 0) { throw "Go build failed for $exe" }
    Write-Output $exe
} finally {
    Pop-Location
}
