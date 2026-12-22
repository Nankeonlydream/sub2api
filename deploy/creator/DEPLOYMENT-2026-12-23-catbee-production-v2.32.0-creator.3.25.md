# 2026-12-23 catbee.online 上线记录

左侧 catbee-production 的 app 服务从 `2.32.0-creator.3.22`（`f7fbba930`）升级至 `2.32.0-creator.3.25`。保留已有上游 v2.32.0 和 Channel Monitor 缓存指标改动（`e5a8eacfb`）。本次未合并另行发布且包含工单迁移的 v2.32.1。

- [Creator image 构建](https://github.com/Nankeonlydream/sub2api/actions/runs/51140808858) 成功，ready.py 核验提交 `7d5226effd36a53c209d189a27704e4bbb4a3add`。
- 新镜像为 `ghcr.io/nankeonlydream/sub2api@sha256:f4314a8b32734786ff75c09b021450b54377acd3e4d24ebff1fa02eef84c7467`。
- 原镜像为 `ghcr.io/nankeonlydream/sub2api@sha256:4d91de2043bdf43d5c227da389d1927340bdaa565d9d9da27fea16d9d3c80cf4`。
- 成功记录为 `/root/sub2api-creator-release/2.32.0-creator.3.25-20261222T192105-474055/DEPLOYED_OK`。

升级器确认无待执行迁移，未执行迁移，保留原配置。只重建应用，未备份数据库，未改动右侧。容器健康，复查时重启次数为 0。Compose 的容器 revision 标签仍覆盖为旧值，实际镜像摘要、镜像 revision、容器内 release.json 和二进制版本均已独立核验。

公网 /health 返回 ok，/creator 入口引用的 CreatorStudioView-BR8kgfcU.js 与容器内 SHA256 一致，均为 `f2bd8ba1c43f490fecd62abc516d2edcfe5c453ddfaf3740253d760e805ea854`。真实 1K 预设校验通过。

本地定向测试覆盖 GPT-6.3 多轮历史、会话绑定、档位识别和 Channel Monitor。单独运行的本地全量 service 单测未通过。未执行付费生成。转发测试不能证明连续重画 SVG 的质量已恢复。
