# 素材文件存 MinIO，元数据存 MongoDB

二进制素材文件不进 MongoDB：图片/音频文件存自建 MinIO（S3 兼容，docker 部署，与现有 MongoDB 部署方式一致），MongoDB 只存素材元数据文档（类型、来源、license、Caption、生成参数、质检分、状态、MinIO key）。选 S3 兼容协议是为了将来平迁云对象存储时无需改代码。
