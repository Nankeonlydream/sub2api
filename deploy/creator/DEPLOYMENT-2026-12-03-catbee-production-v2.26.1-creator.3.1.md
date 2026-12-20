# CatBee 2.26.1-creator.3.1 部署（2026-12-03，北京时间）

## 部署结果

- 目标主机：公网 `45.66.157.18`，主机名 `371958.214681.sys.ipv4.io`（识别为节点 `catbee-production`）。
- 版本：`2.26.1-creator.3.1`。
- 应用源码提交：`30aa1b9ed3364047935318870a88e22f559dc5fe`（`Release 2.26.1-creator.3.1`），前置前端提交 `27e580ca4`（`Refine Creator Studio sizing, redraw progress and the complete video card`）。
- 镜像：`ghcr.io/nankeonlydream/sub2api@sha256:6efe3c9e752e14954d418b35e605891afa92c745655280ee0560c9c5b6e3b309`。
- 升级前镜像：`ghcr.io/nankeonlydream/sub2api@sha256:7d3d7b3dd0bc068c01cdfd5d046ee10c2d7c1bcb11005e06d40f0fb511e7ea9a`（`2.26.1-creator.3.0`，提交 `e61444968`）。
- 部署环境：`/root/catbee-production`，`docker compose -p catbee-production -f compose.json`，服务 `app`，容器 `sub2api`。
- 新容器：`6b9211facf337ff550099dadcb7cc3d8f513a80ee2a1024747e56f36775a5ab2`，状态 `healthy`。
- `postgres`、`redis` 容器未重启（`Up 5 days`），仅应用容器被重建。
- 环境变量、挂载、端口与网络由 `config_preserved: true` 校验通过；本次未安装 Prism，未改动右侧 `yapi.asia` 与左侧 `catbee.online` 节点。

## 放在这个版本里的内容

- 创作中心图片尺寸默认改为比例模式（`imageSizeMode` 默认 `'ratio'`）。
- 新增参考图输出格式自适应：按参考图的 MIME 选择 webp / jpeg / png，仅在 `image2` 能力且处于图片模式时生效。
- 重绘任务改用逐格进度展示（`redrawnImageSlots` / `redrawnImageProgress`），移除原「完整视频准备中」的延迟揭示逻辑。
- 对应单测 `CreatorStudioView.spec.ts` 新增 121 行，全量 236 项通过后由 CI 构建镜像。

## 部署过程

- 沿用已安装的 `creator-upgrade`（SHA256 `d827dc9abc812be93ef0bcb98b1e23b1ace46776e4d958cf4451428d51fa8dfa`），未重装。
- 三段式执行：附带目标摘要的 check-only → `--apply` → 独立复核。
- check-only 与 apply 输出均为 `PENDING_MIGRATIONS []`，`ISOLATED_CREATOR_OK`，`CHECK_OK`。
- 单容器停旧起新，切换期间有秒级不可用窗口；本次无迁移，无库结构变更。

## 迁移

无。`PENDING_MIGRATIONS []`，`applied_migrations: []`，未触碰数据库，按既定约定未做数据库备份。

## 验证

- 部署器输出 `DEPLOYMENT_COMPLETE`：版本 `2.26.1-creator.3.1`、revision `30aa1b9ed3364047935318870a88e22f559dc5fe`、`health: "healthy"`、`config_preserved: true`。
- 独立复核：`--status` 指向新摘要且 `healthy`；`docker ps` 为 `sub2api|6efe3c9e752e|Up (healthy)`，redis / postgres 仍为原容器 `Up 5 days (healthy)`。
- 容器内 `sub2api -version` 输出 `Sub2API 2.26.1-creator.3.1 (commit: 30aa1b9ed3364047935318870a88e22f559dc5fe, built: unknown)`。
- `GET /health` 返回 200。
- `GET /assets/CreatorStudioView-DOzynXef.js` 返回 200，服务端取回内容 SHA256 `46e748a707cfde3c951ed2fc2592c42a471c622f9177059920fc2f098ec5ac50`，与镜像内 `ISOLATED_CREATOR_OK` 报告的资源摘要完全一致。
- 仓库首页 HTML 中未用 grep 命中原资源名（该页面不内联 Creator 分块文件名），因此以直接取 `assets/` 路径与摘要比对为准。
- 未进行付费图片/视频生成测试。

## 记录

- 发布记录目录：`/root/sub2api-creator-release/2.26.1-creator.3.1-20261202T182636-2286692`。
- 上一版本记录目录保留：`/root/sub2api-creator-release/2.26.1-creator.3.0-20261202T172904-2268112`。
- 磁盘上仍留有旧镜像 `7d3d7b3dd0bc`（3.0）与 `4e61d470d4dc`（2.23.0），未删除任何内容。
