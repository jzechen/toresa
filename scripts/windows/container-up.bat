@echo off
REM 容器栈拉起脚本（#85）—— podman machine 启动 → compose 拉起 mongo + MinIO + manager。
REM 首次使用请把下面的 compose 目录改成你机器的实际路径（仓库根，含 docker-compose.yml）。
setlocal
set "TORESA_DIR=D:\toresa"

if not exist "%TORESA_DIR%\docker-compose.yml" (
  echo [ERROR] 未找到 compose 文件: %TORESA_DIR%\docker-compose.yml —— 请编辑本脚本顶部的 TORESA_DIR。
  pause & exit /b 1
)

REM podman machine：已在跑则跳过（start 对 running machine 直接成功返回）
podman machine start 2>nul
if errorlevel 1 podman machine list

REM DOCKER_HOST 指向 podman machine 的 npipe（见 docs/development.md Windows + Podman 节）
set "DOCKER_HOST=npipe:////./pipe/podman-machine-default"
cd /d "%TORESA_DIR%"
docker compose up -d --build

REM 探活：manager /healthz（无鉴权），mongo/MinIO 状态看 docker compose ps
timeout /t 5 /nobreak >nul
curl -s http://127.0.0.1:9302/healthz
echo.
docker compose ps
