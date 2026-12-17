# Seedance 迁移到 ZenVeo（2026-12-16）

依据：[新站接入指南](https://zenveo.vip/docs?guide=unified&category=video)、[视频规范](https://zenveo.vip/docs/openapi-video.json?v=public-20261128)、[公开目录](https://zenveo.vip/api/pricing)、[旧站 11 月 14 日快照](seedance-catalog-2026-11-14.json)。当前网页指定 `https://zenveo.vip/v1`，OpenAPI 规范列出 `https://www.v6k.top`。两者均支持根路径或 `/v1`，请求使用账号保存的原地址，不跨域转发密钥。

[本地价目表（2026-12-17）](seedance-zenveo-prices-2026-12-17.md)：本地充值 ¥1 到账 1 额度。ZenVeo 的本地单价 = 上游人民币单价 × 2，分组倍率 1。不能直接将接口的美元数值乘 2。本次上游页面折算为人民币的比例是 7.3。同步模型不会自动重写售价。

## 旧型号是否还能用？

旧快照的 36 个型号有 3 个同名，另 1 个大小写不同。下列仅为名称对照，不代表供应线路、效果、价格或每个可选时长相同。另 32 个不自动替换。旧站 TT 曾排除 16、17 秒，KK 曾排除 27 秒；新站仅公示范围，首次测试建议从 5 秒开始。

| 旧站 | ZenVeo 原始 ID | CatBee 新 ID | 新站公开规格 |
|---|---|---|---|
| TTseadanco2.5-720 | TTseadanco2.5-720 | `zenveo-ttseadanco2.5-720` | 720p，5–30 秒，按秒 |
| KKseadanco2.5 | kkseadanco2.5 | `zenveo-kkseadanco2.5` | 720p，5–30 秒，按条 |
| 稳定seadanco2.5-720 | 稳定seadanco2.5-720 | `zenveo-稳定seadanco2.5-720` | 720p，5–30 秒，按条 |
| BBseadanco2.5-480 | BBseadanco2.5-480 | `zenveo-bbseadanco2.5-480` | 480p，5–30 秒，按秒 |

新站公开 default/all 视频条目 39 个，其中 26 个作为本模块候选，8 个其他系列、2 个分辨率矛盾、3 个缺少可确认价格的条目不启用。`pending` 记录原因；`unconfirmed` 仅保留上次快照中本次未列出的记录，不用于新映射。完整清单见 [内置目录](../backend/internal/service/zenveo_video_catalog.json)。

## 切换步骤

1. 重新构建并启动修改后的后端，刷新前端。**新建** DeepSeek 平台 API Key 账号（沿用本项目 Seedance 分组方式），使用 OpenAI 兼容协议、自定义 Base URL `https://zenveo.vip/v1` 和新站视频 Key。不要在旧账号上直接换 URL 和 Key。
2. 在模型限制白名单中点击「同步上游模型」，检查映射左侧 `zenveo-…` 与右侧原始 ID，保存账号并关联视频分组。同步只匹配新 Key 的 `/v1/models` 与已审核目录的交集。不要给新账号配置旧模型通配符。若返回空、分页或报错，请检查 Key 权限；原有映射不会被清空。
3. 在分组的 Seedance 视频定价中单独填写新 ID 售价，按条或按秒以该行标示为准。留空不售，0 表示免费；不沿用旧站积分换算，不把公开上游单价自动作为用户售价。首次可用独立测试分组。
4. 用该分组的 CatBee Key 打开创作中心 → 视频 → Seedance，确认可选型号、参考图上限、预计价格。经费用授权后再实测 1 条，核对状态、下载与账单。上游提交超时或结果不明先查订单，勿重复提交。回退时撤下新型号价格，保留已有任务对应账号直至完成。

## API 和历史视频

客户端仍调用 CatBee `POST /v1/videos`，示例：

```json
{"model":"zenveo-ttseadanco2.5-720","prompt":"日落时海浪轻拍沙滩","seconds":5,"aspect_ratio":"16:9"}
```

`images` 接受公开直链或内联 PNG/JPEG/WebP。内联图由后端逐张上传至新站 `/v1/media`，使用返回的顶层 `url`；新站说明上传素材保留 24 小时，这不是成片保存期限。支持相应素材的型号可通过 API 的 `videos`、`audios` 传公网直链；创作中心沿用参考图界面。未接入首尾帧、编辑、延长或自动时长。

轮询 `GET /v1/videos/{id}`，`completed` 后凭同一 CatBee Key 请求 `GET /v1/videos/{id}/content`，无需上游返回 URL。原有任务继续使用原账号；未发现跨站导入或用新 Key 查询旧任务的保证。建议趁旧站可用下载重要成片。已下载的本地文件无需迁移。

## 更新目录

`python3 tools/sync_zenveo_video_catalog.py` 默认只读对比。`--write --keep-missing` 保留公开列表缺失记录但暂停这些映射，需人工复核变更并重新构建；不会写入数据库。不要把 Key 写进仓库。使用受限 Key 时，未列出不等于全站下架。
