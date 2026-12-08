package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeHarvestFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogDiscovery(t *testing.T) {
	dir := t.TempDir()
	writeHarvestFixture(t, filepath.Join(dir, "src", "capabilities.json"), `{"version":1,"core":[{"package":"src/queue","description":"Queue persistence","keywords":["任务"],"apis":["Store"]}]}`)
	writeHarvestFixture(t, filepath.Join(dir, "plugins", "catalog.json"), `{"version":1,"plugins":[{"name":"storage","description":"Memory storage","packages":["plugins/storage/memory"],"capabilities":["queue"]}]}`)
	entries, err := loadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := searchCatalog(entries, "QUEUE 任务"); len(got) != 2 || got[0].Name != "src/queue" || got[1].Kind != "plugin" {
		t.Fatal(got)
	}
	if got := searchCatalog(entries, "unmatched"); len(got) != 0 {
		t.Fatal(got)
	}
	if got := catalogHints(entries, json.RawMessage(`"github.com/liangyt123/stepharbor/src/queue.Store.Apply"`)); len(got) != 1 || got[0].Name != "src/queue" {
		t.Fatal(got)
	}
	if got := catalogHints(entries, json.RawMessage(`"github.com/liangyt123/stepharbor/src/queueother.Store.Apply"`)); len(got) != 0 {
		t.Fatal(got)
	}
	writeHarvestFixture(t, filepath.Join(dir, "src", "capabilities.json"), `{"version":2,"core":[{}]}`)
	if _, err := loadCatalog(dir); err == nil {
		t.Fatal("unsupported index accepted")
	}
}

func TestHarvestAuditProjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	const report = `{"Structure":{"IdenticalBodies":[{"Members":[{"Symbol":"private.example/foo.A"}]}],"Overlap":[{"Shared":["operation"]}],"ForwardChains":[{}]},"Mechanisms":{"Groups":[{"Operation":"github.com/liangyt123/stepharbor/src/queue.Store.Apply"}]},"FunctionGraph":{"Execution":{"Groups":[{}],"Repeats":[{}]}}}`
	writeHarvestFixture(t, path, report)
	entries := []catalogEntry{{Kind: "core", Name: "src/queue", Package: "src/queue"}}
	r, err := scanHarvest(path, moduleInfo{Version: "v0.1.0"}, entries)
	if err != nil || r.Total != 6 || len(r.Candidates) != 6 || r.CatalogVersion != "v0.1.0" {
		t.Fatal(r, err)
	}
	if r.Candidates[0].Kind != "identical-body" || !strings.Contains(string(r.Candidates[0].Evidence), "private.example") || len(r.Candidates[5].CatalogHints) != 1 {
		t.Fatal(r)
	}
	if !strings.Contains(r.Notice, "Do not publish") {
		t.Fatal(r.Notice)
	}
	for _, invalid := range []string{`{}`, `{"Structure":{},"Mechanisms":{},"FunctionGraph":{}}`, `{} {}`} {
		writeHarvestFixture(t, path, invalid)
		if _, err := scanHarvest(path, moduleInfo{}, nil); err == nil {
			t.Fatal("invalid audit accepted")
		}
	}
}

func TestHarvestBoundedCandidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	groups := make([]json.RawMessage, harvestLimit+1)
	for i := range groups {
		groups[i] = json.RawMessage(`{}`)
	}
	report := map[string]any{"Structure": map[string]any{"IdenticalBodies": groups}, "Mechanisms": map[string]any{}, "FunctionGraph": map[string]any{"Execution": map[string]any{}}}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	writeHarvestFixture(t, path, string(raw))
	r, err := scanHarvest(path, moduleInfo{}, nil)
	if err != nil || r.Total != harvestLimit+1 || len(r.Candidates) != harvestLimit || r.Omitted != 1 {
		t.Fatal(r.Total, len(r.Candidates), err)
	}
	var dst any
	if err := readBoundedJSON(path, 10, &dst); err == nil {
		t.Fatal("oversized report accepted")
	}
}
