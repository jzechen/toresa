@echo off
REM ACE-Step (音乐/音效) 手动拉起脚本 —— 官方 Gradio 服务。
REM 注意显存换班纪律：与 ComfyUI 互斥，同时只跑一个（见 docs/deployment.md 第 3 节）。
setlocal
set "ACESTEP_DIR=D:\ai\ACE-Step"

if not exist "%ACESTEP_DIR%" (
  echo [ERROR] 未找到 ACE-Step 目录: %ACESTEP_DIR% —— 请编辑本脚本顶部的 ACESTEP_DIR。
  pause & exit /b 1
)
cd /d "%ACESTEP_DIR%"

REM 端口固定 7865（Gradio 默认）。v1-3.5B 代码（2025-05，#60 选型钉版）的 app.py
REM 不接受 --cpu_offload/--overlapped_decode（#62 文档所引为官方 Space 配置，源码无此参数）；
REM PYTHONUTF8=1 防 Windows GBK 控制台在服务日志打印 Unicode 字符时崩溃（真机踩坑 #66）；
REM HF_HUB_DISABLE_XET=1 禁 Xet 下载协议（本网络 CAS 端点不通，走经典 HTTP；
REM 权重已预取入 HF 缓存，启动时的元数据校验同样需要此开关，真机踩坑 #66）。
set "PYTHONUTF8=1"
set "HF_HUB_DISABLE_XET=1"
if exist "%ACESTEP_DIR%\.venv\Scripts\python.exe" (
  .venv\Scripts\python.exe app.py --port 7865
) else (
  python app.py --port 7865
)
