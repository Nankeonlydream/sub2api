# CatBee 2.28.7-creator.3.1 部署（2026-12-12，北京时间）

## 部署结果

- 目标主机：公网 `45.66.157.18`，主机名 `371958.214681.sys.ipv4.io`（识别为节点 `catbee-production`）。
- 版本：`2.28.7-creator.3.1`。
- 应用源码提交：`87d775d19e2d97af5aae210079eb7b36d324bc4b`（`Merge upstream v2.28.7 into Creator (2.28.7-creator.3.1)`）。
- 镜像：`ghcr.io/nankeonlydream/sub2api@sha256:7ed89d77bfc23d7112065ce55b6181d85a10b4fe34a176bf44c2fa2b1535edbc`。
- 升级前镜像：`ghcr.io/nankeonlydream/sub2api@sha256:6efe3c9e752e14954d418b35e605891afa92c745655280ee0560c9c5b6e3b309`（`2.26.1-creator.3.1`，提交 `30aa1b9ed`）。
- 部署环境：`/root/catbee-production`，`docker compose -p catbee-production -f compose.json`，服务 `app`，容器 `sub2api`。
- 新容器：`6c6d97bf26867835910682d76be0264f628e85ed3e67fc24027e8361689f4349`，状态 `healthy`。
- `postgres`、`redis` 容器未重启（`Up 2 weeks`），仅应用容器被重建。
- 环境变量、挂载、端口与网络由 `config_preserved: true` 校验通过；本次未安装 Prism，未改动右侧 `yapi.asia` 与左侧 `catbee.online` 节点。

## 放在这个版本里的内容

- 吸收上游 v2.28.5 / v2.28.6 / v2.28.7 三个版本。
- v2.28.7 上游改动：GPT-6.3 Astra 默认价卡；修复独立搜索端点误将整个模型置为冷却的问题。
- Creator Studio 与真实 1K 尺寸保持不变，镜像标签为 `2.28.7-creator.3.1`。

## 部署过程

- 镜像由 GitHub Actions 工作流 `creator-image.yml` 构建（run `48946860196`，结论 success），推送两个标签 `2.28.7-creator.3.1` 与 `creator-sha-87d775d19e2d97af5aae210079eb7b36d324bc4b`，镜像内带 revision 标签。
- 本地 `deploy/creator/ready.py 2.28.7-creator.3.1` 校验通过：manifest amd64、revision 与 HEAD 一致、存在对应的成功 CI run。
- 沿用已安装的 `creator-upgrade`，未重装。三段式执行：check-only → `--apply` → 独立复核。
- check-only 输出 18 个 `PENDING_MIGRATIONS`、`ISOLATED_CREATOR_OK`、`CHECK_OK: production unchanged`。
- 单容器停旧起新，切换期间有秒级不可用窗口。

## 迁移

本次共应用 18 个迁移，逐个 grep 确认全部为新增表 / 新增列 / 新增索引，无 `drop table`、`drop column`、`truncate`、`delete from`、类型收窄或数据改写：

`239_add_qq_provider_type.sql`、`243_ollama_cloud_channel_monitor_provider.sql`、`404_ai_ops_emergency.sql`、`405_ops_error_report_metadata.sql`、`406_group_forced_tier_oauth_only.sql`、`406_oauth_initial_proxy_fence.sql`、`407_oauth_initial_proxy_reservations.sql`、`408_oauth_initial_proxy_daily_usage.sql`、`409_reconcile_qq_provider_type.sql`、`409_upstream_cost_guard_scan.sql`、`410_binance_uid_payment.sql`、`410_channel_monitor_stream_probe.sql`、`411_okx_uid_payment.sql`、`412_agent_group_reseller.sql`、`413_video_task_history.sql`、`414_video_task_observations.sql`、`415_white_label_subsites.sql`、`416_company_teams.sql`。

按既定约定未做数据库备份（`database_backup: false`）。

## 验证

- 部署器输出 `DEPLOYMENT_COMPLETE`：版本 `2.28.7-creator.3.1`、revision `87d775d19e2d97af5aae210079eb7b36d324bc4b`、`health: "healthy"`、`config_preserved: true`、`applied_migrations` 为上述 18 项。
- 独立复核：`creator-upgrade --status` 指向新摘要且 `healthy`；`docker ps` 为 `sub2api Up 2 minutes (healthy)`，redis / postgres 仍为原容器 `Up 2 weeks (healthy)`。
- 容器内 `sub2api -version` 输出 `Sub2API 2.28.7-creator.3.1 (commit: 87d775d19e2d97af5aae210079eb7b36d324bc4b, built: unknown)`。
- `GET /health` 返回 `200`。
- 隔离冒烟容器内 `ISOLATED_CREATOR_OK`：`/assets/CreatorStudioView-DHsQtNqY.js`，SHA256 `56ec86cfc0d0adef71465cc22e4389b962d65ca4c49391b04bc9303e5f5d1a83`。
- 未进行付费图片/视频生成测试。

## 记录

- 发布记录目录：`/root/sub2api-creator-release/2.28.7-creator.3.1-20261212T075716-1996990`。
- 上一版本记录目录保留：`/root/sub2api-creator-release/2.26.1-creator.3.1-20261202T182636-2286692`。
- 旧镜像 `6efe3c9e752e`（2.26.1-creator.3.1）仍留在磁盘上，未删除任何内容。
