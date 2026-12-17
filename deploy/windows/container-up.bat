@echo off
REM 容器栈拉起脚本（#85，#66 真机校正）—— podman machine 启动 → compose 拉起 mongo + MinIO + manager。
REM 首次使用请把下面的仓库根路径改成你机器的实际路径（compose 文件固定在 deploy\docker-compose.yml）。
setlocal
set "TORESA_DIR=D:\toresa"

if not exist "%TORESA_DIR%\deploy\docker-compose.yml" (
  echo [ERROR] 未找到 compose 文件: %TORESA_DIR%\deploy\docker-compose.yml —— 请编辑本脚本顶部的 TORESA_DIR。
  pause & exit /b 1
)

REM podman machine：已在跑则跳过（start 对 running machine 直接成功返回）
podman machine start 2>nul
if errorlevel 1 podman machine list

REM Windows + Podman：docker CLI 不在位时用 podman compose（外部 provider docker-compose，
REM 见 docs/development.md Windows + Podman 节）；compose 文件在 deploy\，必须 -f 显式指定
cd /d "%TORESA_DIR%"
podman compose -f deploy\docker-compose.yml up -d --build

REM 探活：manager /healthz（无鉴权），mongo/MinIO 状态看 podman compose ps
timeout /t 5 /nobreak >nul
curl -s http://127.0.0.1:9302/healthz
echo.
podman compose -f deploy\docker-compose.yml ps
