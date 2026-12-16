-- Migration: 422_channel_monitor_sort_order
--
-- V1 渠道监控新增手动排序。管理端列表与用户端渠道状态页统一按
-- (sort_order, id) 升序展示，管理端可上下移动调整。
--
-- 初始化沿用此前管理端列表的顺序（id 倒序，新建的在前）。仅在所有行都还是
-- 默认值时初始化，重复执行不会覆盖已调整过的顺序。

ALTER TABLE channel_monitors
  ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0;

UPDATE channel_monitors m
SET sort_order = o.pos
FROM (
  SELECT id, ROW_NUMBER() OVER (ORDER BY id DESC) AS pos
  FROM channel_monitors
) o
WHERE m.id = o.id
  AND NOT EXISTS (SELECT 1 FROM channel_monitors WHERE sort_order <> 0);

CREATE INDEX IF NOT EXISTS idx_channel_monitors_sort_order ON channel_monitors (sort_order);

COMMENT ON COLUMN channel_monitors.sort_order IS
  'manual display order; admin list and user status page sort by (sort_order, id)';
