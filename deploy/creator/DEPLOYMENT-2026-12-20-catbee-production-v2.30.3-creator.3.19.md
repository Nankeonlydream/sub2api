# 2026-12-20 catbee.online 升级记录

仅更新用户指定的 `45.66.157.18`，主机名为 `371958.214681.sys.ipv4.io`，项目为 `catbee-production`。只重建服务 `app`，保留原配置。PostgreSQL 和 Redis 容器 ID 未变。未备份数据库，未执行付费生成。

- 原版本为 `2.29.6-creator.3.18`，提交为 `0095d53cb`。
- 上线版本为 `2.30.3-creator.3.19`，提交为 `5c655f5ca98f955aea9dffb4fc7e7f983be03ed0`。
- [Creator 构建](https://github.com/Nankeonlydream/sub2api/actions/runs/50632933937) 成功，ready.py 校验通过。
- 固定镜像为 `ghcr.io/nankeonlydream/sub2api@sha256:c0d426dbb98d5114414302ec659e55bfe22013fe76a42aa6a944158a751d67f8`。
- 成功记录位于 `/root/sub2api-creator-release/2.30.3-creator.3.19-20261220T144407-3655788/DEPLOYED_OK`。

## 迁移

首次切换触发 180 秒健康检查超时，应用自动回退成功。已登记 429，430 的三个索引有效，430 尚未登记。没有足够日志确定超时根因。

在原应用继续服务期间，使用同一固定镜像的 `-migrate-only` 完成剩余迁移。429 至 435 共七项均完成。逐项核对了镜像清单的 529 条记录，所有校验值均匹配。再次执行升级器时已无待迁移项。回退镜像不会撤销这些迁移。

严格只读检查 `-check-migrations` 仍会报告旧版 Creator 的 `235_creator_model_allowlist_compat.sql` 未识别。其校验值与历史提交 `a12bcf964` 一致。另一条历史记录 `242_drop_platform_check_constraints.sql` 与提交 `eefa7dd9d` 一致，程序已识别其为 270 的旧名。保留两条原记录，未更改迁移校验规则。若将来启用严格校验启动模式，需先处理 235 兼容性。

## 验收

升级器返回 `DEPLOYMENT_COMPLETE`。独立复查容器健康，重启次数为 0。公网 `/health`、`/creator` 和入口脚本均返回 200。公网 `/assets/CreatorStudioView-7yfKYUEY.js` 与容器 SHA256 均为 `b4f34615f5185969a8ba619df6144fa2ed7f07a2391bfe15418c66f022d413ee`，确认保留真实 1K 预设。
