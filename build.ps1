# Local build: the web UI (web/ -> internal/web/dist/app, embedded into the server), then
#   dist/farmchestra.exe                      Windows tray program
#   dist/farmchestra-server.exe               Windows server
#   dist/linux-amd64/farmchestra-server       Linux server
#   dist/linux-arm64/farmchestra-server       Linux server (Raspberry Pi and other ARM boards)
# Releases are not built here: GitHub Actions builds them from the repository (.goreleaser.yaml).
# -SkipUI reuses the last UI build. Executables are never packed (no UPX): packers trip antivirus programs.
param([string]$Version = "dev", [switch]$SkipUI)

$ErrorActionPreference = "Stop"

if (-not $SkipUI) {
    Push-Location web
    try {
        if (-not (Test-Path node_modules)) { npm ci; if ($LASTEXITCODE -ne 0) { throw "npm ci failed" } }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "UI build failed" }
    } finally { Pop-Location }
}

$ld = "-s -w -X main.version=$Version"
$builds = @(
    @{ GOOS = "windows"; GOARCH = "amd64"; Out = "dist/farmchestra-server.exe";             Pkg = "./cmd/farmchestra-server"; Ld = $ld },
    @{ GOOS = "windows"; GOARCH = "amd64"; Out = "dist/farmchestra.exe";                    Pkg = "./cmd/farmchestra";        Ld = "$ld -H windowsgui" },
    @{ GOOS = "linux";   GOARCH = "amd64"; Out = "dist/linux-amd64/farmchestra-server";     Pkg = "./cmd/farmchestra-server"; Ld = $ld },
    @{ GOOS = "linux";   GOARCH = "arm64"; Out = "dist/linux-arm64/farmchestra-server";     Pkg = "./cmd/farmchestra-server"; Ld = $ld }
)

# Windows resources (icon, version, manifest) from build/windows/*.json, when go-winres is installed:
#   go install github.com/tc-hib/go-winres@latest
$winres = Get-Command go-winres -ErrorAction SilentlyContinue
if (-not $winres) { $p = Join-Path (go env GOPATH) "bin/go-winres.exe"; if (Test-Path $p) { $winres = $p } }
$numeric = if ($Version -match '^\d+\.\d+\.\d+$') { $Version } else { "0.0.0" }
foreach ($name in "farmchestra", "farmchestra-server") {
    Remove-Item "cmd/$name/*.syso" -ErrorAction SilentlyContinue
    if ($winres) {
        Push-Location "cmd/$name"
        try {
            & $winres make --in "../../build/windows/$name.json" --arch amd64 --product-version $numeric --file-version $numeric
            if ($LASTEXITCODE -ne 0) { throw "go-winres failed for $name" }
        } finally { Pop-Location }
    } else {
        Write-Host "go-winres not found: $name.exe gets no icon or version information"
    }
}

New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = "0"
try {
    foreach ($b in $builds) {
        $env:GOOS = $b.GOOS
        $env:GOARCH = $b.GOARCH
        Write-Host "building $($b.Out)"
        go build -trimpath -ldflags $b.Ld -o $b.Out $b.Pkg
        if ($LASTEXITCODE -ne 0) { throw "build failed for $($b.Out)" }
    }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Remove-Item "cmd/farmchestra/*.syso", "cmd/farmchestra-server/*.syso" -ErrorAction SilentlyContinue
}
