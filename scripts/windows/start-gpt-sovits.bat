@echo off
REM GPT-SoVITS (TTS 语音克隆) 拉起脚本 —— 官方 Windows 一键整合包，api_v2 HTTP 服务。
REM 本服务是唯一常驻项（2-4GB 显存），可与换班中的 ComfyUI/ACE-Step 并存。
setlocal
set "GPTSOVITS_DIR=D:\ai\GPT-SoVITS"

if not exist "%GPTSOVITS_DIR%" (
  echo [ERROR] 未找到 GPT-SoVITS 目录: %GPTSOVITS_DIR% —— 请编辑本脚本顶部的 GPTSOVITS_DIR。
  pause & exit /b 1
)
cd /d "%GPTSOVITS_DIR%"

REM api_v2 默认监听 127.0.0.1:9880（与 docs/deployment.md 端口总表一致）。
REM 模型/参考音频等参数见官方 api_v2 文档，按需追加。
runtime\python.exe api_v2.py -a 127.0.0.1 -p 9880
