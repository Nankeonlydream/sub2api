# 2026-12-16 catbee.online 升级至 2.29.5-creator.3.2

- 节点：`catbee-production`，主机名 `371958.214681.sys.ipv4.io`，公网 `45.66.157.18`。
- 升级前：`2.29.4-creator.3.1`（提交 `72cad361f`），镜像 `ghcr.io/nankeonlydream/sub2api@sha256:41a4fa723d7b77dc03323c536bfb0ca765033fa17515af79206949a1a0d8d914`。
- 升级后：`2.29.5-creator.3.2`，源码提交 `d1361d3f3235805683cdbc498d4f2dd66e96051d`。
- 镜像：`ghcr.io/nankeonlydream/sub2api@sha256:6351c6baaf3dc5ec9df245c0a4daa1a1c82015b36c851cb977c07cf6eec025a3`。
- CI：https://github.com/Nankeonlydream/sub2api/actions/runs/49722305425 （成功，`ready.py` 核对 revision 一致）。

## 内容

- 上游 v2.29.5：全站用量优惠（#1333）、GPT-6.3 Astra 原生媒体（#1336）、内嵌应用 OAuth 授权（#1337、#1338）、手机端添加账号平台选择修复（#1334）。合并无冲突。
- Creator 3.2：V1 渠道监控手动排序；用户端卡片显示缓存率（1 小时）、可用率、首 Token；分区头显示分组倍率和模型数，移除对话延迟和端点 PING。
- 本地排序迁移原编号 420 与上游冲突，改为 `422_channel_monitor_sort_order.sql`。

## 过程与结果

1. `creator-upgrade --status`：节点与主机名正确，原容器 healthy。
2. 不带 `--apply` 隔离检查：`CHECK_OK`，`ISOLATED_CREATOR_OK`。
3. `--apply`：`DEPLOYMENT_COMPLETE`，health healthy，`config_preserved: true`，`database_backup: false`。
4. 已执行迁移：`420_usage_discount.sql`、`421_oauth_apps.sql`、`422_channel_monitor_sort_order.sql`。镜像回退不会撤销这些迁移。
5. 服务器记录：`/root/sub2api-creator-release/2.29.5-creator.3.2-20261216T060127-1693166`。
6. 公网验证：`https://catbee.online/health` 返回 200 `{"status":"ok"}`；`/creator` 返回 200；`/assets/CreatorStudioView-DOYFU4QP.js` SHA256 为 `22ada859cc39f76e53b8e05cf9add5a8798410224f78edb830eb082f654e0b5d`，与新容器一致。

## 局限

- 应用完成后 SSH 会话被远端断开，原因未查；公网服务正常。
- 未备份数据库，未做付费生成测试，未在浏览器中逐页验收。
- ZenVeo 视频渠道与 Muse/Seedance/MiniMax 计费调整仍是本地未提交改动，不在本次镜像中。
