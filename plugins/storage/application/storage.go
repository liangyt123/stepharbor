// Package appstorage is an opt-in combined storage facade. For an isolated
// build, import the selected backend's Storage factory directly.
package appstorage

import (
	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	memoryqueue "github.com/liangyt123/stepharbor/plugins/storage/memory"
	storagejoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	sqlitequeue "github.com/liangyt123/stepharbor/plugins/storage/sqlite"
)

func SQLite(path string) stepharbor.Storage { return sqlitequeue.Storage(path) }
func Memory() stepharbor.Storage            { return memoryqueue.Storage() }
func SQL(adapter gormqueue.Store, prefix string) stepharbor.Storage {
	return storagejoin.Storage(adapter, prefix)
}
func Redis(adapter redisqueue.Store) stepharbor.Storage { return redisqueue.Storage(adapter) }
