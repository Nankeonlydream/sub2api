package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChannelMonitorSortOrderMigration(t *testing.T) {
	content, err := FS.ReadFile("422_channel_monitor_sort_order.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")

	require.Contains(t, sql, "ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0")
	// 只在全部为默认值时初始化，重复执行不覆盖手动顺序。
	require.Contains(t, sql, "NOT EXISTS (SELECT 1 FROM channel_monitors WHERE sort_order <> 0)")
	require.Contains(t, sql, "CREATE INDEX IF NOT EXISTS idx_channel_monitors_sort_order")
}
