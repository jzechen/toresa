@echo off
REM 容器栈停止脚本（#85）—— compose 停止并移除容器（数据卷保留，重启不丢库）。
REM 首次使用请把下面的 compose 目录改成你机器的实际路径（仓库根，含 docker-compose.yml）。
setlocal
set "TORESA_DIR=D:\toresa"

if not exist "%TORESA_DIR%\docker-compose.yml" (
  echo [ERROR] 未找到 compose 文件: %TORESA_DIR%\docker-compose.yml —— 请编辑本脚本顶部的 TORESA_DIR。
  pause & exit /b 1
)

set "DOCKER_HOST=npipe:////./pipe/podman-machine-default"
cd /d "%TORESA_DIR%"
docker compose down
