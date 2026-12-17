@echo off
REM ComfyUI (生图) 手动拉起脚本 —— 官方便携包 v0.48.x，不加 CLI flags（默认 DynamicVRAM + async-offload 即最优）。
REM 首次使用请把下面的安装目录改成你机器的实际路径（避免中文与空格）。
setlocal
set "COMFYUI_DIR=D:\ai\ComfyUI_windows_portable"

if not exist "%COMFYUI_DIR%" (
  echo [ERROR] 未找到 ComfyUI 目录: %COMFYUI_DIR% —— 请编辑本脚本顶部的 COMFYUI_DIR。
  pause & exit /b 1
)
cd /d "%COMFYUI_DIR%"

REM 便携包内置 Python；入口是 ComfyUI\main.py（v0.48 便携包布局，run_nvidia_gpu.bat 同款参数
REM 含 -s 与 --windows-standalone-build）；端口固定 8188（与 docs/deployment.md 端口总表一致）。
python_embeded\python.exe -s ComfyUI\main.py --windows-standalone-build --port 8188
