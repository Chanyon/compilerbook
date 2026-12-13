# Cross-check the interpreter, VM and native ELF backends on every example.
# Run from the code/ directory:  pwsh -File check.ps1
$ErrorActionPreference = "Stop"
$Distro = "Ubuntu-24.04"   # change this if your WSL distribution has another name

go build -o cub.exe ./cmd/cub
if (-not (Test-Path cub.exe)) { throw "build failed" }

$tmp = Join-Path $env:TEMP "cub-check"
New-Item -ItemType Directory -Force $tmp | Out-Null

$tests = @()
foreach ($f in Get-ChildItem examples/*.cub) {
    $tests += [pscustomobject]@{ Path = $f.FullName; Name = $f.BaseName }
}
$tests += [pscustomobject]@{
    Path = (Resolve-Path examples/modules/app/main.cub).Path
    Name = "modules-app"
}

$failed = 0
foreach ($f in $tests) {
    $name = $f.Name
    $runOut = & .\cub.exe run $f.Path 2>&1 | Out-String
    $vmOut = & .\cub.exe vm $f.Path 2>&1 | Out-String
    if ($runOut -ne $vmOut) {
        Write-Host "FAIL vm   $name"
        $failed++
        continue
    }

    $elf = Join-Path $tmp "$name.elf"
    & .\cub.exe build $f.Path -o $elf | Out-Null
    $winElf = (Resolve-Path $elf).Path
    $wslElf = "/mnt/" + $winElf.Substring(0, 1).ToLower() + $winElf.Substring(2).Replace('\', '/')
    $nativeOut = wsl -d $Distro -- bash -c "cp '$wslElf' /tmp/cub-check-$name && chmod +x /tmp/cub-check-$name && /tmp/cub-check-$name" 2>&1 | Out-String
    if ($runOut -ne $nativeOut) {
        Write-Host "FAIL elf  $name"
        $failed++
        continue
    }
    Write-Host "ok        $name"
}

Remove-Item -Force cub.exe -ErrorAction SilentlyContinue
if ($failed -ne 0) {
    Write-Host "$failed example(s) failed"
    exit 1
}
Write-Host "all examples passed"
