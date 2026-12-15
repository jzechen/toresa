# Windows 启动脚本

推理服务的手动拉起脚本与容器栈启停脚本，配合 `docs/deployment.md` 使用。

- `container-up.bat` —— 容器栈拉起（podman machine → compose 拉起 mongo + MinIO + manager，末尾探活 /healthz）
- `container-down.bat` —— 容器栈停止（compose down，数据卷保留）
- `start-comfyui.bat` —— 生图（ComfyUI 便携包，端口 8188）
- `start-ace-step.bat` —— 音乐/音效（ACE-Step 官方 Gradio，端口 7865）
- `start-gpt-sovits.bat` —— TTS 语音克隆（GPT-SoVITS api_v2，端口 9880）

## 使用前

1. 每个脚本顶部的目录变量改成你机器的实际路径（**避免中文与空格**）。
2. 显存换班纪律：**ComfyUI 与 ACE-Step 互斥，同时只跑一个**；GPT-SoVITS 可常驻。

## 容器侧（开机自启）

`container-up.bat` / `container-down.bat` 覆盖日常启停；如需随登录自动拉起，把 `container-up.bat` 的动作写进一个 `.ps1`，用任务计划程序（taskschd.msc）注册为「登录时触发」；注销/删除任务即撤销自启。推理服务同理（触发本目录对应 `.bat`），默认**不做**自启。
