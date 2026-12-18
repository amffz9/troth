# Run from a Visual Studio Developer PowerShell with Go on PATH.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$resourceCompiler = Get-Command rc.exe -CommandType Application -ErrorAction Stop
$resourceConverter = Get-Command cvtres.exe -CommandType Application -ErrorAction Stop
$temp = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid().ToString()))

Push-Location -LiteralPath $root
try {
    go run ./build/windows-icon design/troth-knot.png build/troth.ico
    if ($LASTEXITCODE -ne 0) { throw 'Could not generate troth.ico.' }

    Copy-Item -LiteralPath build/troth.ico -Destination (Join-Path $temp.FullName 'troth.ico')
    Push-Location -LiteralPath $temp.FullName
    try {
        # Wails 3.1 loads group icon resource 3 for the native window.
        Set-Content -LiteralPath troth.rc -Encoding ASCII -Value '3 ICON "troth.ico"'
        & $resourceCompiler.Source /nologo /l 0x409 /fo troth.res troth.rc
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile Windows icon resources.' }

        $machines = [ordered]@{ amd64 = 'X64'; arm64 = 'ARM64'; '386' = 'X86'; arm = 'ARM' }
        foreach ($target in $machines.GetEnumerator()) {
            $name = "icon_windows_$($target.Key).syso"
            & $resourceConverter.Source /NOLOGO "/MACHINE:$($target.Value)" "/OUT:$name" troth.res
            if ($LASTEXITCODE -ne 0) { throw "Could not generate $name." }

            # CVTRES records the build time in the COFF header.
            $object = [IO.File]::ReadAllBytes((Join-Path $temp.FullName $name))
            [Array]::Clear($object, 4, 4)
            # Go's PE linker rejects CVTRES absolute compiler metadata. Mark the
            # two unreferenced symbols undefined without shifting relocation indexes.
            $symbols = [BitConverter]::ToInt32($object, 8)
            foreach ($offset in @($symbols, ($symbols + 18))) {
                $symbol = [Text.Encoding]::ASCII.GetString($object, $offset, 8)
                if ($symbol -in '@comp.id', '@feat.00') {
                    [Array]::Clear($object, ($offset + 8), 6)
                }
            }
            [IO.File]::WriteAllBytes((Join-Path $root "cmd/troth/$name"), $object)
        }
    } finally {
        Pop-Location
    }
} finally {
    Pop-Location
    Get-ChildItem -LiteralPath $temp.FullName -File | ForEach-Object { Remove-Item -LiteralPath $_.FullName }
    Remove-Item -LiteralPath $temp.FullName
}
