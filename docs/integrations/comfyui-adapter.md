# ComfyUI 本地生图 Adapter（`comfyui`）

> 关联：地图 [#58](https://github.com/jzechen/toresa/issues/58) 票 [#64](https://github.com/jzechen/toresa/issues/64)；选型依据 [#59](https://github.com/jzechen/toresa/issues/59)（研究文档 `research/local-image-gen` 分支 `docs/integrations/local-image-gen.md`）。部署拓扑（Windows 同机：ComfyUI 原生跑 GPU 只听 127.0.0.1:8188，manager 走 Podman 容器经 `host.containers.internal` 访问宿主机）由设计票 [#62](https://github.com/jzechen/toresa/issues/62) 定稿。协议依据 ADR-0002（非标协议走 Adapter）。

## 接入形态

ComfyUI 没有 OpenAI 兼容端点，Adapter 走其原生 workflow 异步协议：

1. `POST {baseURL}/prompt` 提交 workflow（ComfyUI API 格式 JSON），响应返回 `prompt_id`；`node_errors` 非空表示 workflow 校验失败，直接报错；
2. 轮询 `GET {baseURL}/history/{prompt_id}`（500ms 间隔）直到产出 `outputs.images` 或 `status.status_str == "error"`；整体等待上限由 profile 的 `waitTimeout` 配置（秒，缺省 600 = 10 分钟——远大于 8GB 单图 ≤60s 硬约束；视频等长任务 profile 配 1800–3600 覆盖 ComfyUI 队列等待，ADR-0010）；
3. `GET {baseURL}/view?filename=&subfolder=&type=` 下载图片字节。

官方推荐的 WebSocket 通知（`/ws?clientId=`）是轮询的同构替代，v1 不引入长连接依赖；如后续批量大可切换。

## Provider Profile 配置

```yaml
generation:
  profiles:
    - name: "comfyui-local"
      type: "generate"
      baseURL: "http://host.containers.internal:8188"   # manager 跑容器时；宿主机直跑用 127.0.0.1:8188
      model: "flux2_klein_4b_fp8.safetensors"           # 仅入库存档（Asset.model）；实际模型由 workflow 固定
      adapter: "comfyui"
      workflow: '<workflow 模板 JSON，见下节>'
```

- `workflow` 为该 Adapter 专属字段（`config.ProviderProfile.Workflow`），必须配置；缺失时生成请求报「requires a workflow template」。
- `waitTimeout` 为该 Adapter 专属的可选字段（`config.ProviderProfile.WaitTimeout`，秒；缺省 600）。视频/3D 等长任务 profile 配 1800–3600（ADR-0010：域内多任务并发提交后，单张产物的等待含其他任务的排队耗时）。
- settings API（`/admin/settings/generation`）与热更新（ADR-0006）同样携带 `workflow` 与 `waitTimeout` 字段。

## Workflow 模板占位符

Adapter 渲染模板后提交，占位符共六种（`${source}` 仅视频 i2v 请求注入，#74）：

| 占位符 | 注入值 | 语法约束 |
|---|---|---|
| `${prompt}` | Caption 驱动的生成提示词（ADR-0003） | 可内嵌在更长字符串中 |
| `${model}` | `profile.Model` | 可内嵌 |
| `${seed}` | 变体种子（整型，可追溯可复现） | 必须独占一个字符串值（替换为数字） |
| `${width}` / `${height}` | 生成尺寸（`Size`「宽x高」解析；图像未下发时默认 1024x1024，视频默认 832x480，#74） | 同上 |
| `${source}` | i2v 源视频上传后的服务端引用名（`/upload/image`，#74） | 仅视频 transform 请求；t2v/生图模板不得含它 |

模板中残留未注入的 `${...}` 在提交前即报错，不进服务端。

## FLUX.2-Klein 4B Distilled 工作流模板（首选模型）

权重包 `Comfy-Org/flux2-klein`：`flux2_klein_4b_fp8.safetensors`（模型）+ `qwen_3_4b_fp4_flux2.safetensors`（文本编码器）+ `flux2-vae.safetensors`，放入 `ComfyUI/models/` 对应目录。4 步蒸馏、CFG 1：

```json
{
  "44": {"class_type": "UNETLoader", "inputs": {"unet_name": "flux2_klein_4b_fp8.safetensors", "weight_dtype": "fp8_e4m3fn"}},
  "45": {"class_type": "CLIPLoader", "inputs": {"clip_name": "qwen_3_4b_fp4_flux2.safetensors", "type": "flux2", "device": "default"}},
  "46": {"class_type": "VAELoader", "inputs": {"vae_name": "flux2-vae.safetensors"}},
  "6":  {"class_type": "CLIPTextEncode", "inputs": {"text": "${prompt}", "clip": ["45", 0]}},
  "5":  {"class_type": "EmptySD3LatentImage", "inputs": {"width": "${width}", "height": "${height}", "batch_size": 1}},
  "3":  {"class_type": "KSampler", "inputs": {"seed": "${seed}", "steps": 4, "cfg": 1.0, "sampler_name": "euler", "scheduler": "simple", "denoise": 1, "model": ["44", 0], "positive": ["6", 0], "negative": ["6", 0], "latent_image": ["5", 0]}},
  "8":  {"class_type": "VAEDecode", "inputs": {"samples": ["3", 0], "vae": ["46", 0]}},
  "9":  {"class_type": "SaveImage", "inputs": {"filename_prefix": "toresa", "images": ["8", 0]}}
}
```

> 上表节点名/参数以 ComfyUI 官方教程 workflow（docs.comfy.org/tutorials/flux/flux-2-klein，API 格式导出）为准；换 Z-Image Turbo / SDXL 时在 ComfyUI 内导出对应 API 格式 JSON，把 prompt/seed/宽高/模型名换成占位符即可，Adapter 不感知具体模型。

## 视频链路（#74）

ComfyUI Adapter 同时具备 `VideoGenerator`（TextToVideo，t2v 再生成）与 `VideoTransformer`（ImageToVideo，i2v 变换）能力（#74，镜像 AudioGenerator/AudioTransformer 先例）。与生图共用同一 profile 形态，差别只在 workflow 模板与产物键：

- **产物提取**：history outputs 不只认 `images` 键——VHS Video Combine 把产物记在 `gifs`（新版 `videos`）键下，提取按 images → gifs → videos 顺序取第一个；
- **占位符**：视频模板可用全部生图占位符 + `${source}`（i2v 源视频上传后的服务端引用名，仅 transform 请求注入；t2v 模板不得含 `${source}`）；视频未下发 Size 时缺省 **832x480**（480P 级，#71 产物约束），生图缺省仍为 1024x1024；
- **下载限界**：视频产物 `/view` 下载上限按模态放宽为 **256 MiB**（`maxGeneratedVideoSize`），生图维持 20 MiB；
- **i2v 源注入**：`POST {baseURL}/upload/image`（multipart，字段名 `image`），响应 `{"name", "subfolder", "type"}`，`${source}` 注入 `name`（子目录非空时 `name [subfolder]`）；
- **等待上限**：视频 profile 配 `waitTimeout: 1800–3600`（ADR-0010）。

### 真机核对项（仅假服务端按官方 API 形状验证，落地前必核）

以下请求/响应形状仅在 httptest fake 上按 ComfyUI 官方文档与社区 VHS 节点文档验证，**未经真机核对，不视为已验证**（CODING_STANDARDS 规则 8）：

1. **`/upload/image`**：multipart 字段名、响应 `name/subfolder/type` 结构、覆盖同名文件行为（当前以随机文件名上传，重试会残留输入目录孤儿文件）；
2. **`${source}` 引用值**：LoadImage/LoadVideo 类节点输入值是否接受裸 `name`（子目录非空时 `name [subfolder]` 的 ComfyUI 约定）；
3. **VHS 产物键名**：`gifs` vs `videos`（VHS 版本差异），以及 filename 是否恒带扩展名（Adapter 由扩展名推导产物容器格式，回退请求期望值/`mp4`）；
4. **视频 caption/评分的 `video_url` 内容块**：DashScope compatible-mode 对 qwen-vl 系的内嵌视频形态——v1 以 `{"type": "video_url", "video_url": {"url": "data:video/<fmt>;base64,..."}}` 下发，模型卡对内嵌 base64 视频（而非公网 URL/oss://）的实际接受度、大小上限需真机核对；载荷上限客户端侧现为 base64 40 MiB（原始约 30 MiB，`generation.MaxCaptionVideoRaw`）；
5. **i2v 首帧抽取**：v1 由 workflow 内 VHS_LoadVideo 在服务端抽帧（纯 Go 抽帧不可行且部署禁 ffmpeg CLI 的取舍，见票-resolution）——真机核对 LoadVideo 节点在 manager 触发的 i2v 工作流中取到的帧是否为预期首帧。

## GPU 互斥与失败语义（#62/#64，ADR-0010 域化）

- 本地推理 Adapter 按**模态域**占卡（`generation.LocalAdapterDomain`）：`comfyui` 域（生图/视频/3D 同走 ComfyUI 单实例，**域内不互斥**——并发提交入队，串行由 ComfyUI 自身任务队列保证）与 `ace-step` 域（音乐/音效）。域与域之间互斥（8GB 显存单卡换班）：占用方任务运行中时，另一域的触发拒绝（HTTP 409 `Conflict`，语义为「目标域被另一域占用」），任务终态释放。
- 常驻服务（`gpt-sovits`，2–4GB）与云端 Adapter（`dashscope-image` 等）、OpenAI 兼容主干不经域槽，行为不变。
- 失败语义不变：ComfyUI 连接拒绝即时失败、任务置 failed；重新触发同批幂等恢复（变体按 `(source_id, variant_no)` 覆盖）。云端兜底为手动切换 profile（同类型云端 profile 并存，ADR-0010），无自动 fallback。

## 实测待办（落地时回填）

- 单图耗时 @8GB 实测（预期 6~20s），回填研究文档估算；
- FLUX.3 Image Klein（int8-convrot 5.8GB，官方明示支持 8GB 卡）并列对比；**注意 Kommunity License（年收入 <$5M 商用免费）**；
- 8GB 卡上 FLUX.2-Klein 官方标称 8.4GB 显存占用，offload 代价未一手验证——超限时换 Z-Image Turbo int8（6.2GB）或 SDXL-Lightning。
