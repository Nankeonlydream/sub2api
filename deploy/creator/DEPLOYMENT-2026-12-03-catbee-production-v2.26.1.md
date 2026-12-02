# CatBee 2.26.1-creator.3.0 部署（2026-12-03，北京时间）

## 部署结果

- 目标主机：公网 `45.66.157.18`，主机名 `371958.214681.sys.ipv4.io`（`socket.gethostname()` 识别为节点 `catbee-production`）。
- 版本：`2.26.1-creator.3.0`。
- 应用源码提交：`e61444968cdc4fb24efacac1c0768baad80e9d80`，包含 `creator-upgrade` 镜像任务超时提升至 60 分钟的修复。
- 镜像：`ghcr.io/nankeonlydream/sub2api@sha256:7d3d7b3dd0bc068c01cdfd5d046ee10c2d7c1bcb11005e06d40f0fb511e7ea9a`。
- 升级前镜像：`ghcr.io/nankeonlydream/sub2api@sha256:4e61d470d4dccd2b07490df1aee441c657e48fc996b2ed6b5d482c7d62196a28`（`2.23.0-creator.3.0`，提交 `cd9b6c826`）。
- 部署环境：`/root/catbee-production`，`docker compose -p catbee-production -f compose.json`，服务 `app`，容器 `sub2api`。
- 新容器：`2fd8a1619fdbdb31be9555722746e3ef489ed44ea218af7b5d85787db23a6bdb`，`127.0.0.1:8080->8080/tcp`，状态 `healthy`。
- `postgres`、`redis` 容器未重启（`Up 5 days`），仅应用容器按 `up -d --no-deps --pull never` 切换。
- 环境变量、挂载、端口与网络由 `config_preserved: true` 校验通过；本次未安装 Prism，未改动右侧 `yapi.asia` 与左侧 `catbee.online` 节点。

## 部署过程

- 本次新主机首次上机，先为该主机名注册 `catbee-production` 配置档（提交 `efa81940e`），17 项 `test_upgrade` 单测通过后从固定提交安装 `creator-upgrade`，安装后 SHA256 与本地一致：`d827dc9abc812be93ef0bcb98b1e23b1ace46776e4d958cf4451428d51fa8dfa`。
- 按三段式执行：`--status` 确认节点与健康状态 → 附带目标摘要的 check-only（拉取镜像、`release.json` 校验、隔离冒烟容器与 Creator 1K 资源校验、迁移兼容检查，`CHECK_OK`）→ `--apply`。
- 无法做到无感更新：单容器停旧起新，另有 21 条迁移在启动时执行，期间服务不可用；建议后续仍安排在低峰期。

## 迁移

本次应用 21 条迁移：

`249_mcp_oauth.sql`、`387_oauth_429_independent_tests.sql`、`388_provider_profit_cost_mode.sql`、`389_oauth_429_observation_indexes.sql`、`390_remove_oauth_429_daily_budget.sql`、`391_oauth_429_observation_fences.sql`、`392_usage_procurement_cost_snapshot.sql`、`393_account_usage_financial_rollups.sql`、`394_domestic_route_probe.sql`、`395_account_usage_unit_rate_cost.sql`、`396_account_profit_cost_evidence.sql`、`397_profit_operations_token_basis.sql`、`398_drop_user_traffic.sql`、`398_profit_operations_nonunit_token_basis.sql`、`399_channel_monitor_v3_component_models.sql`、`399_remove_oauth_429_model_blocks.sql`、`400_drop_request_diagnostics.sql`、`400_quality_429_rounds.sql`、`401_usage_sla_excluded.sql`、`402_free_service_tier_statistics.sql`、`403_mcp_oauth_lifecycle_fence.sql`。

其中两处不可逆：`398_drop_user_traffic.sql` 删除流量统计表、`400_drop_request_diagnostics.sql` 删除请求诊断表。回滚镜像不会恢复这两张表；本次未做数据库备份（按既定约定）。

## 验证

- 部署器输出 `DEPLOYMENT_COMPLETE`，版本、revision、健康状态、配置保持、迁移全部校验通过。
- 独立复核：`--status` 显示新镜像与 `healthy`；`docker ps` 为 `sub2api|127.0.0.1:8080->8080/tcp|Up (healthy)`；容器内 `sub2api -version` 输出 `2.26.1-creator.3.0`。
- `GET /health` 返回 200；`GET /assets/CreatorStudioView-DkpdwAWI.js` 返回 200，包含 1024×688 / 688×1024 / 1024×768 / 768×1024 真实 1K 尺寸标记，SHA256 `2c09aec8d31b14e5cf228ebd8eb5ba59737fcbe1403958bed64dedf34c967446`。
- 未进行付费图片/视频生成测试。

## 记录

- 发布记录目录：`/root/sub2api-creator-release/2.26.1-creator.3.0-20261202T172904-2268112/`（`DEPLOYED_OK`、`release.json`）。
- 本地未提交的 `CreatorStudioView.vue` 与对应单测修改不在本次镜像内，未随本版本上线。
