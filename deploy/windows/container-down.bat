@echo off
REM 容器栈停止脚本（#85，#66 真机校正）—— compose 停止并移除容器（数据卷保留，重启不丢库）。
REM 首次使用请把下面的仓库根路径改成你机器的实际路径（compose 文件固定在 deploy\docker-compose.yml）。
setlocal
set "TORESA_DIR=D:\toresa"

if not exist "%TORESA_DIR%\deploy\docker-compose.yml" (
  echo [ERROR] 未找到 compose 文件: %TORESA_DIR%\deploy\docker-compose.yml —— 请编辑本脚本顶部的 TORESA_DIR。
  pause & exit /b 1
)

cd /d "%TORESA_DIR%"
podman compose -f deploy\docker-compose.yml down
