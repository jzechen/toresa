# 生成服务以 OpenAI 兼容协议为主干，专用适配器为补充

生成能力必须支持个人自定义（换 base_url/key/model 即可切换服务），因此抽象为 config.yaml 中的 Provider Profile。图片类生成服务基本兼容 OpenAI 协议，作为主干直接覆盖（DashScope 兼容模式、各类中转站零成本接入）；Replicate/fal 上的音频模型及未来自建 ComfyUI 等不走标准协议的服务，各写一个 Adapter，从同一套 Profile 读配置，对任务调度层透明。

## Considered Options

- 全部统一 OpenAI 兼容协议：最简洁，但接不了音频托管服务
- 每家供应商独立 adapter：最灵活，但每接一家都要写代码，与"个人可定制"诉求相悖
