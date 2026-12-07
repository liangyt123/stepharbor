package main

import (
	"path/filepath"
	"time"

	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
)

// openDemoProvider owns only the synthetic runner and its independent ledger.
// The caller closes it after the workflow runtime stops.
func openDemoProvider(dir string) (executor.Executor, artifact.Store, func(), error) {
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "experiments.db"))
	if err != nil {
		return nil, nil, nil, err
	}
	if err := db.AutoMigrate(&executionRow{}); err != nil {
		closeDB()
		return nil, nil, nil, err
	}
	blobs, err := artifact.NewFilesystem(filepath.Join(dir, "artifacts"), 1<<20)
	if err != nil {
		closeDB()
		return nil, nil, nil, err
	}
	url, closeRunner, err := demoruntime.ServeLoopback(executionService(db, blobs))
	if err != nil {
		closeDB()
		return nil, nil, nil, err
	}
	closeProvider := func() {
		closeRunner()
		closeDB()
	}
	client, err := executor.NewHTTP(url, "", 10*time.Second, 1<<20)
	if err != nil {
		closeProvider()
		return nil, nil, nil, err
	}
	return client, blobs, closeProvider, nil
}
