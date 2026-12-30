$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$icon = Join-Path $PSScriptRoot "icon.ico"
if (-not (Test-Path $icon)) {
  @'
from PIL import Image, ImageDraw
img = Image.new("RGBA", (256, 256), (0, 0, 0, 0))
d = ImageDraw.Draw(img)
d.rounded_rectangle((8, 24, 248, 232), radius=48, fill="#2F6FED")
d.rounded_rectangle((8, 24, 248, 80), radius=48, fill="#2F6FED")
d.rectangle((8, 56, 248, 80), fill="#2F6FED")
d.line([(72, 136), (116, 180), (188, 104)], fill="white", width=28, joint="curve")
img.save(r"__ICON_PATH__", sizes=[(16, 16), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
'@.Replace("__ICON_PATH__", $icon) | python -
  if ($LASTEXITCODE -ne 0) { throw "icon generation failed" }
}

$workRoot = Join-Path $PSScriptRoot "_work"
New-Item -ItemType Directory -Force -Path (Join-Path $root "dist\windows"), $workRoot | Out-Null

python -m PyInstaller --noconfirm --clean --onefile --console --name agent-checkin-cli `
  --paths core --hidden-import agent_checkin --add-data "$root\config.example.json;." `
  --icon "$icon" --distpath "$root\dist\windows" `
  --workpath "$workRoot\cli" --specpath "$workRoot\spec-cli" "$root\core\agent_checkin.py"
if ($LASTEXITCODE -ne 0) { throw "CLI exe build failed" }

python -m PyInstaller --noconfirm --clean --onefile --windowed --name AgentCheckin `
  --paths core --paths desktop --hidden-import agent_checkin --hidden-import local_creds --hidden-import toast `
  --hidden-import ui_theme --hidden-import app_windows `
  --collect-submodules cryptography --icon "$icon" --distpath "$root\dist\windows" `
  --workpath "$workRoot\tray" --specpath "$workRoot\spec-tray" "$root\desktop\tray_app.py"
if ($LASTEXITCODE -ne 0) { throw "Tray exe build failed" }

Write-Host "Windows build complete: dist\windows\AgentCheckin.exe, dist\windows\agent-checkin-cli.exe"
