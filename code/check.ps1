# Cross-check interpreter, VM, stack ELF and register-allocated ELF on every example.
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

    $elfReg = Join-Path $tmp "$name.reg.elf"
    & .\cub.exe regbuild $f.Path -o $elfReg | Out-Null
    $winReg = (Resolve-Path $elfReg).Path
    $wslReg = "/mnt/" + $winReg.Substring(0, 1).ToLower() + $winReg.Substring(2).Replace('\', '/')
    $regOut = wsl -d $Distro -- bash -c "cp '$wslReg' /tmp/cub-check-$name-reg && chmod +x /tmp/cub-check-$name-reg && /tmp/cub-check-$name-reg" 2>&1 | Out-String
    if ($runOut -ne $regOut) {
        Write-Host "FAIL reg  $name"
        $failed++
        continue
    }

    $elfDirect = Join-Path $tmp "$name.regdirect.elf"
    & .\cub.exe regbuild $f.Path -o $elfDirect -direct | Out-Null
    $winDirect = (Resolve-Path $elfDirect).Path
    $wslDirect = "/mnt/" + $winDirect.Substring(0, 1).ToLower() + $winDirect.Substring(2).Replace('\', '/')
    $directOut = wsl -d $Distro -- bash -c "cp '$wslDirect' /tmp/cub-check-$name-direct && chmod +x /tmp/cub-check-$name-direct && /tmp/cub-check-$name-direct" 2>&1 | Out-String
    if ($runOut -ne $directOut) {
        Write-Host "FAIL reg-direct $name"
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
